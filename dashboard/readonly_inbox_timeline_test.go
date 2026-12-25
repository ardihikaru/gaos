package main

// The stepper on the read-only page of an inbox item (docs/designs/inbox-item-timeline.md, D-178).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Words of an item. The option and the answer's text are on the answered step since D-180; the
// others (itMarks) no step and no poll answer may carry: the link is a bearer credential.
const (
	itMarkActor    = "MARK-ANSWERER-zq1"
	itMarkOption   = "MARK-OPTION-zq2"
	itMarkText     = "MARK-ANSWER-TEXT-zq3"
	itMarkQuestion = "MARK-QUESTION-zq4"
	itMarkContext  = "MARK-CONTEXT-zq5"
	itMarkError    = "MARK-DELIVERY-ERROR-zq6"
	itMarkSource   = "MARK-SOURCE-zq7"
)

var itMarks = []string{itMarkActor, itMarkQuestion, itMarkContext, itMarkError, itMarkSource}

// itItem is an inbox item as ExternalGet would answer it.
func itItem(status, delivery string, attempts int, by string) ExternalItem {
	x := ExternalItem{Status: status, ProductID: "p-1", Delivery: ExternalDelivery{State: delivery, Attempts: attempts, LastError: itMarkError}}
	x.ExternalID, x.Title, x.Question, x.Context, x.Source = "it-1", "Blocked", itMarkQuestion, itMarkContext, itMarkSource
	x.Options = []QuestionOption{{Label: itMarkOption}, {Label: "No"}}
	x.AskedAt, x.Deadline, x.AskedBy = 1000, 9000, by
	if status != ExtOpen {
		x.Choice, x.Text, x.AnsweredAt = 1, itMarkText, 1100
		x.AnsweredBy = &AnswerSource{Kind: "gaos", Client: "back-office", Actor: itMarkActor}
	}
	if attempts > 0 || delivery != DeliveryPending {
		x.Delivery.LastAt = 1160
	}
	return x
}

// TestInboxTimelineSteps: the rows, the count, the percent and the outcome of an inbox item in each of
// its states; the answered row carries the chosen option, the channel and the note, the name only of
// someone who answered by link, and no row carries a back-office account or the delivery error (TC-1528).
func TestInboxTimelineSteps(t *testing.T) {
	for _, tc := range []struct {
		name     string
		x        ExternalItem
		kinds    string
		done     int
		percent  int
		terminal bool
		outcome  string
		detail   string // of the last row
		elapsed  string
	}{
		{"open", itItem(ExtOpen, DeliveryPending, 0, ""), "asked waiting expected", 1, 33, false, roRun, "", ""},
		{"answered, not sent", itItem(ExtAnswered, DeliveryPending, 0, ""), "asked answered sending", 2, 66, false, roRun, "", ""},
		{"answered, two failed attempts", itItem(ExtAnswered, DeliveryPending, 2, ""), "asked answered sending", 2, 66, false, roRun, "2 dari 5 percobaan gagal", ""},
		{"delivered", itItem(ExtAnswered, DeliveryDelivered, 1, ""), "asked answered delivered", 3, 100, true, roDone, "", "2 mnt"},
		{"expired and delivered", itItem(ExtExpired, DeliveryDelivered, 1, ""), "asked expired delivered", 3, 95, true, roFail, "", "2 mnt"},
		{"gave up", itItem(ExtAnswered, DeliveryGaveUp, 5, ""), "asked answered gave-up", 3, 95, true, roFail, "5 percobaan", "2 mnt"},
		{"another client's, answered", itItem(ExtAnswered, DeliveryPending, 0, "portal"), "asked answered", 2, 100, true, roDone, itMarkOption + " · di GAOS", "1 mnt"},
		{"another client's, open", itItem(ExtOpen, DeliveryPending, 0, "portal"), "asked waiting", 1, 50, false, roRun, "batas " + pageTime(9000), ""},
	} {
		tl := buildInboxTimeline(tc.x)
		var kinds []string
		for i, st := range tl.Steps {
			kinds = append(kinds, st.Kind)
			if st.Index != i || st.Column != "" {
				t.Errorf("%s: row %d has index %d and column %q", tc.name, i, st.Index, st.Column)
			}
		}
		last := tl.Steps[len(tl.Steps)-1]
		if got := strings.Join(kinds, " "); got != tc.kinds || tl.Done != tc.done || tl.Total != len(tl.Steps) || tl.Percent != tc.percent ||
			tl.Terminal != tc.terminal || tl.Outcome != tc.outcome || last.Detail != tc.detail || tl.Elapsed != tc.elapsed {
			t.Errorf("%s: rows %q done %d/%d percent %d terminal %v outcome %q last detail %q elapsed %q; want %q %d %d %v %q %q %q",
				tc.name, got, tl.Done, tl.Total, tl.Percent, tl.Terminal, tl.Outcome, last.Detail, tl.Elapsed,
				tc.kinds, tc.done, tc.percent, tc.terminal, tc.outcome, tc.detail, tc.elapsed)
		}
		if tl.Heading != "Perjalanan pertanyaan" || tl.Since != "pertanyaan masuk" || tl.Status != tc.x.Status {
			t.Errorf("%s: heading %q since %q status %q", tc.name, tl.Heading, tl.Since, tl.Status)
		}
		raw, _ := json.Marshal(tl)
		for _, m := range itMarks {
			if strings.Contains(string(raw), m) {
				t.Errorf("%s: the journey carries %q", tc.name, m)
			}
		}
	}
	open := buildInboxTimeline(itItem(ExtOpen, DeliveryPending, 0, ""))
	if open.Steps[1].Detail != "batas "+pageTime(9000) || open.Steps[1].State != "active" || open.Steps[2].State != "expected" || open.Steps[2].Label != "Terkirim ke QA tool" {
		t.Errorf("an open item waits with its deadline, then expects the delivery: %+v", open.Steps)
	}
	done := buildInboxTimeline(itItem(ExtAnswered, DeliveryDelivered, 1, ""))
	if done.Steps[1].Delta != "+1 mnt" || done.Steps[2].Delta != "+1 mnt" || done.Steps[0].Delta != "" {
		t.Errorf("each row after the first shows the wait since the one before: %+v", done.Steps)
	}
	// the answered row: what was answered, through what, and the note
	for _, c := range []struct {
		by     *AnswerSource
		choice int
		detail string
	}{
		{&AnswerSource{Kind: "gaos", Client: "back-office", Origin: "gaos.example", Actor: itMarkActor}, 1, itMarkOption + " · di GAOS"},
		{&AnswerSource{Kind: "link", Client: "qa-tools", Actor: "Budi"}, 2, "No · lewat tautan jawaban oleh Budi (nama tidak diverifikasi)"},
		{&AnswerSource{Kind: "link", Client: "qa-tools"}, 2, "No · lewat tautan jawaban"},
		{&AnswerSource{Kind: "qa-tool", Client: "qa-tools", Origin: "qa.example", Actor: itMarkActor}, ChoiceOther, "Jawaban sendiri · lewat QA tool"},
		{&AnswerSource{Kind: "portal", Client: "portal", Actor: itMarkActor}, 1, itMarkOption + " · lewat klien lain"},
		{nil, 1, itMarkOption},
		{&AnswerSource{}, 0, ""},
	} {
		x := itItem(ExtAnswered, DeliveryPending, 0, "")
		x.AnsweredBy, x.Choice = c.by, c.choice
		st := buildInboxTimeline(x).Steps[1]
		if st.Kind != "answered" || st.Detail != c.detail || st.Note != itMarkText || strings.Contains(st.Detail, itMarkActor) || strings.Contains(st.Detail, "example") {
			t.Errorf("answered by %+v choice %d: detail %q note %q; want %q", c.by, c.choice, st.Detail, st.Note, c.detail)
		}
	}
	for _, x := range []ExternalItem{itItem(ExtOpen, DeliveryPending, 0, ""), itItem(ExtExpired, DeliveryDelivered, 1, "")} {
		for _, st := range buildInboxTimeline(x).Steps {
			if st.Note != "" {
				t.Errorf("a %s item has a note on step %q", x.Status, st.Kind)
			}
		}
	}
	bare := itItem(ExtOpen, DeliveryPending, 0, "")
	bare.AskedAt, bare.Deadline = 0, 0
	if b := buildInboxTimeline(bare); b.Steps[0].Time != "—" || b.Steps[1].Detail != "" || b.Elapsed != "" {
		t.Errorf("an item with no times shows a dash and no deadline: %+v", b)
	}
}

// itWorld is a server with one open inbox item on p-1.
type itWorld struct {
	srv *server
	st  *MemStore
	h   http.Handler
}

func newITWorld(t *testing.T, ids ...string) *itWorld {
	t.Helper()
	srv, st := newTestServer(t)
	for _, id := range ids {
		if _, _, _, err := st.AskExternal(t.Context(), "p-1", ExternalAsk{ExternalID: id, Title: "Blocked <b>job</b>", Label: itMarkSource,
			Question: itMarkQuestion, Context: itMarkContext, Options: []QuestionOption{{Label: itMarkOption}, {Label: "No"}}}); err != nil {
			t.Fatalf("AskExternal: %v", err)
		}
	}
	return &itWorld{srv: srv, st: st, h: srv.routes()}
}

func (w *itWorld) token(t *testing.T, kind, target string, exp time.Time) string {
	t.Helper()
	key, ok := w.srv.readonlyKey()
	if !ok {
		t.Fatal("no signing key")
	}
	tok, err := signROToken(key, roTokenPayload{ProductID: "p-1", Kind: kind, TargetID: target, Exp: exp.Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (w *itWorld) get(method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func (w *itWorld) answer(t *testing.T, id string) {
	t.Helper()
	if _, err := w.st.AnswerExternal(t.Context(), "p-1", id, ExternalAnswer{Choice: 1, Text: itMarkText,
		By: AnswerSource{Kind: "gaos", Client: "back-office", Actor: itMarkActor}}); err != nil {
		t.Fatalf("AnswerExternal: %v", err)
	}
}

func (w *itWorld) deliver(t *testing.T, id string, attempt int, outcome string) {
	t.Helper()
	if _, err := w.st.RecordExternalDelivery(t.Context(), "p-1", id, attempt, outcome, itMarkError, time.Now().Unix()+90); err != nil {
		t.Fatalf("RecordExternalDelivery: %v", err)
	}
}

// expire moves an item's deadline into the past and runs the sweep, as an item nobody answered in time.
func (w *itWorld) expire(id string) {
	w.st.mu.Lock()
	defer w.st.mu.Unlock()
	for i := range w.st.events {
		if q := w.st.events[i].Payload.Question; q != nil && q.ExternalID == id {
			q.Deadline = time.Now().Unix() - 5
		}
	}
	w.st.expireExternalLocked(time.Now().Unix())
}

// TestReadOnlyInboxPageShowsTheStepper: the page of an inbox item is server-rendered with the stepper,
// its outcome chip and the tab mark, for an open, a finished and an expired item, and never names the
// answerer or the delivery error (TC-1529).
func TestReadOnlyInboxPageShowsTheStepper(t *testing.T) {
	w := newITWorld(t, "it-1", "it-late")
	far := time.Now().Add(time.Hour)
	tok := w.token(t, "inbox", "it-1", far)

	rec := w.get("GET", "/ro/"+tok)
	body := rec.Body.String()
	for _, want := range []string{`<h2 id="roTlH">Perjalanan pertanyaan</h2>`, `<li class="tl-step" data-state="active"`, `<li class="tl-step" data-state="expected"`,
		"Langkah 1 dari 3", `data-s="run">Berjalan</span>`, "<title>GAOS Read-Only", `data-terminal="0" data-state="">`, "Menunggu jawaban", `data-detail="batas `, `<span id="roFootLead">Read-only link</span>. Expires`, `data-note=""`} {
		if rec.Code != 200 || !strings.Contains(body, want) {
			t.Errorf("the page of an open item (%d) lacks %q", rec.Code, want)
		}
	}
	if rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("the page must set no cookie and be no-store")
	}
	if strings.Contains(body, "roTlReload") || strings.Contains(body, "Muat ulang halaman") || strings.Contains(body, `class="tl-note"`) {
		t.Errorf("the page of an open item has a reload line or a note")
	}
	if strings.Contains(body, "<b>job</b>") || strings.Contains(body, "ZgotmplZ") || strings.Contains(body, " ·  · ") || strings.Contains(body, `<div class="tl-meta"> · `) {
		t.Errorf("the page does not escape the title, or filtered a value, or starts a row with a separator")
	}

	w.answer(t, "it-1")
	w.deliver(t, "it-1", 1, DeliveryDelivered)
	body = w.get("GET", "/ro/"+tok).Body.String()
	for _, want := range []string{`data-terminal="1" data-state="">`, "--p:100%", `data-s="done">Selesai</span>`, "<title>✓ GAOS Read-Only", "Total waktu: ", "sejak pertanyaan masuk", "Dijawab", "Terkirim ke QA tool",
		`data-detail="` + itMarkOption + ` · di GAOS" data-note="` + itMarkText + `"`, `<p class="tl-note">` + itMarkText + `</p>`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of a finished item lacks %q", want)
		}
	}
	if strings.Contains(body, `<li class="tl-step" data-state="expected"`) || strings.Contains(body, `<li class="tl-step" data-state="active"`) || strings.Contains(body, `id="roTlReload"`) {
		t.Errorf("a finished item still shows a step to come")
	}
	for _, m := range []string{itMarkActor, itMarkError, "<dt>Answer</dt>", "<dt>Note</dt>", ">Answer<", ">Note<"} {
		if strings.Contains(body, m) {
			t.Errorf("the page carries %q", m)
		}
	}
	if strings.Count(body, itMarkText) != 2 { // the step's attribute and its note block, nowhere else
		t.Errorf("the answer's text is on the page %d times; want 2, both on the answered step", strings.Count(body, itMarkText))
	}

	w.expire("it-late")
	body = w.get("GET", "/ro/"+w.token(t, "inbox", "it-late", far)).Body.String()
	for _, want := range []string{`<section class="tl" id="roTl" aria-labelledby="roTlH" data-terminal="0" data-state="">`, `<li class="tl-step" data-state="failed"`, "Kedaluwarsa tanpa jawaban", "Menunggu terkirim ke QA tool", "Langkah 2 dari 3"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of an expired item still to be sent lacks %q", want)
		}
	}
	w.deliver(t, "it-late", 1, DeliveryDelivered)
	body = w.get("GET", "/ro/"+w.token(t, "inbox", "it-late", far)).Body.String()
	for _, want := range []string{`<section class="tl" id="roTl" aria-labelledby="roTlH" data-terminal="1" data-state="failed">`, `data-s="fail">Gagal</span>`, "<title>✕ GAOS Read-Only", "--p:95%"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of an expired item lacks %q", want)
		}
	}

	// a card that is not a policy card has no stepper, no chip and no tab mark
	w.st.mu.Lock()
	w.st.tasks = append(w.st.tasks, TaskRecord{ID: "t-plain", DeskID: "p-1", Status: StatusDone, Title: "biasa"})
	w.st.mu.Unlock()
	if r := w.get("GET", "/ro/"+w.token(t, "task", "t-plain", far)); r.Code != 200 || strings.Contains(r.Body.String(), `id="roTl"`) || !strings.Contains(r.Body.String(), "<title>GAOS Read-Only") || !strings.Contains(r.Body.String(), `<span id="roFootLead">Read-only snapshot link</span>. Expires`) {
		t.Errorf("a plain card answered %d with a stepper or a tab mark", r.Code)
	}
}

// TestReadOnlyInboxTimelinePoll: the poll answers for an inbox item, follows it to its end, redraws on
// a failed attempt, is GET only, refuses a bad, an expired and a defect link, carries the answer on its
// answered step and nothing of the question, the answerer or the delivery error; the page's script
// polls a hidden tab for a bounded time and closes the answer form when the item closes (TC-1530).
func TestReadOnlyInboxTimelinePoll(t *testing.T) {
	w := newITWorld(t, "it-1")
	far := time.Now().Add(time.Hour)
	tok := w.token(t, "inbox", "it-1", far)
	poll := func(want string) roTimeline {
		t.Helper()
		rec := w.get("GET", "/ro/"+tok+"/timeline")
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: poll answered %d %q %v", want, rec.Code, rec.Header().Get("Content-Type"), rec.Header())
		}
		for _, m := range append([]string{"heading", "Perjalanan"}, itMarks...) {
			if strings.Contains(rec.Body.String(), m) {
				t.Errorf("%s: the poll carries %q", want, m)
			}
		}
		var tl roTimeline
		if err := json.Unmarshal(rec.Body.Bytes(), &tl); err != nil {
			t.Fatalf("%s: poll body %s: %v", want, rec.Body, err)
		}
		return tl
	}
	if tl := poll("open"); tl.Outcome != roRun || tl.Terminal || tl.Done != 1 || tl.Total != 3 || tl.Status != ExtOpen || tl.Since != "pertanyaan masuk" {
		t.Errorf("open: %+v", tl)
	}
	w.answer(t, "it-1")
	if tl := poll("answered"); tl.Outcome != roRun || tl.Terminal || tl.Done != 2 || tl.Status != ExtAnswered || tl.Steps[2].Detail != "" ||
		tl.Steps[1].Detail != itMarkOption+" · di GAOS" || tl.Steps[1].Note != itMarkText || tl.Steps[0].Note != "" {
		t.Errorf("answered: %+v", tl)
	}
	w.deliver(t, "it-1", 1, "retry")
	if tl := poll("one failed attempt"); tl.Terminal || tl.Steps[2].Detail != "1 dari 5 percobaan gagal" || tl.Steps[2].State != "active" {
		t.Errorf("one failed attempt: %+v", tl)
	}
	w.deliver(t, "it-1", 2, DeliveryDelivered)
	if tl := poll("delivered"); tl.Outcome != roDone || !tl.Terminal || tl.Done != 3 || tl.Percent != 100 || tl.Elapsed == "" {
		t.Errorf("delivered: %+v", tl)
	}

	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		if r := w.get(m, "/ro/"+tok+"/timeline"); r.Code != http.StatusMethodNotAllowed && r.Code != http.StatusNotFound {
			t.Errorf("%s answered %d, want 405", m, r.Code)
		}
	}
	if r := w.get("GET", "/ro/"+tok+"x/timeline"); r.Code != 404 {
		t.Errorf("a tampered token answered %d, want 404", r.Code)
	}
	if r := w.get("GET", "/ro/"+w.token(t, "inbox", "it-1", time.Now().Add(-time.Hour))+"/timeline"); r.Code != 410 {
		t.Errorf("an expired token answered %d, want 410", r.Code)
	}
	if r := w.get("GET", "/ro/"+w.token(t, "inbox", "it-none", far)+"/timeline"); r.Code != 404 {
		t.Errorf("an unknown item answered %d, want 404", r.Code)
	}
	if r := w.get("GET", "/ro/"+w.token(t, "defect", "it-1", far)+"/timeline"); r.Code != 404 {
		t.Errorf("a defect link answered %d, want 404", r.Code)
	}

	page := w.get("GET", "/ro/"+tok).Body.String()
	for _, want := range []string{"IDLE = 300000, QUIET = 600000, HIDDEN_MAX = 1800000", "now - hiddenAt > HIDDEN_MAX ? IDLE : SLOW", `live.textContent = "Tautan tidak lagi tersedia"`, `root.setAttribute("data-stale", "1")`, `li.getAttribute("data-detail")`, `"#" + d.outcome + "#" + d.status`, "var g = ++gen;", `+ "|" + (s.note || "")`, `note: li.getAttribute("data-note") || ""`, `note.textContent = s.note`,
		`if (d.status && d.status !== "open" && window.roAnswerClose) window.roAnswerClose(d.status);`, `if (window.roAnswerClose) window.roAnswerClose("gone"); return; }`, "if (document.hidden) { hiddenAt = Date.now(); next(); } else tick();"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page's script lacks %q", want)
		}
	}
	if strings.Contains(page, "else stop()") || strings.Contains(page, "if (document.hidden) return;") {
		t.Errorf("the page's script still stops polling when the tab is hidden")
	}
}
