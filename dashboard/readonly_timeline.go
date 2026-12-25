package main

// The stepper on the read-only page, and the JSON the page polls. Two kinds of item have one: a
// source:policy task card ("Perjalanan tugas", docs/designs/policy-timeline-and-deploy.md section 5)
// and an inbox item ("Perjalanan pertanyaan", docs/designs/inbox-item-timeline.md, D-178). Every other
// kind renders without it. The link is a bearer credential, so a step is a phrase from a closed set
// with its time. The answered step of an inbox item also carries the answer (D-180): the chosen
// option, the note, and the unverified name of someone who answered by link. Never a back-office
// account, the question or a delivery error.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"
)

// roStep is one rendered row. State: done, active (what is happening now), failed, expected (muted).
type roStep struct {
	Index  int    `json:"i"`
	Label  string `json:"label"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Column string `json:"column"`
	Time   string `json:"time"`
	Delta  string `json:"delta"`
	Detail string `json:"detail,omitempty"`
	// Note is the words of an answer, on the answered step of an inbox item only.
	Note string `json:"note,omitempty"`
}

// roTimeline is the whole stepper; it is also the poll's answer.
type roTimeline struct {
	Steps    []roStep `json:"steps"`
	Done     int      `json:"done"`  // steps behind the card
	Total    int      `json:"total"` // steps behind it and expected ahead
	Percent  int      `json:"percent"`
	Terminal bool     `json:"terminal"`
	Status   string   `json:"status"`
	Column   string   `json:"column"`
	Elapsed  string   `json:"elapsed,omitempty"`
	// Outcome is how the journey stands: run (not finished), done, fail, or stop (a cancelled card).
	Outcome string `json:"outcome"`
	// Heading is the stepper's title. It never changes, so the poll does not carry it.
	Heading string `json:"-"`
	// Since is what Elapsed is counted from.
	Since string `json:"since,omitempty"`
	// Nonce is the page's script nonce, for the stepper's own script.
	Nonce string `json:"-"`
}

// The outcomes of a journey, and the word the page shows for each.
const (
	roRun  = "run"
	roDone = "done"
	roFail = "fail"
	roStop = "stop"
)

// OutcomeWord is the chip's word.
func (t roTimeline) OutcomeWord() string {
	switch t.Outcome {
	case roDone:
		return "Selesai"
	case roFail:
		return "Gagal"
	case roStop:
		return "Dibatalkan"
	}
	return "Berjalan"
}

// TitleMark goes before the page's title, so a finished journey shows on the browser tab.
func (t roTimeline) TitleMark() string {
	switch t.Outcome {
	case roDone:
		return "✓ "
	case roFail:
		return "✕ "
	}
	return ""
}

// roTime is a step's time; "—" when it is not known.
func roTime(at int64) string {
	if at <= 0 {
		return "—"
	}
	return pageTime(at)
}

// roDelta is the wait since the previous step, in Indonesian short units.
func roDelta(sec int64) string {
	switch {
	case sec < 0:
		return ""
	case sec < 60:
		return fmt.Sprintf("+%d dtk", sec)
	case sec < 3600:
		return fmt.Sprintf("+%d mnt", sec/60)
	case sec < 86400:
		return fmt.Sprintf("+%d jam %d mnt", sec/3600, sec%3600/60)
	}
	return fmt.Sprintf("+%d hr %d jam", sec/86400, sec%86400/3600)
}

func roSpan(sec int64) string { return strings.TrimPrefix(roDelta(sec), "+") }

// roAheadWords are the read-only page's words for expectedAhead.
var roAheadWords = map[string]string{"claimed": "Diklaim worker", "pr-policy": "PR repositori kebijakan",
	"pr-docs": "PR repositori dokumentasi", "deploy-done": "Deploy selesai", "done": "Selesai"}

// expectedAhead lists the kinds of the steps still to come on a card that has not closed.
func expectedAhead(steps []TimelineStep) []string {
	claimed, merged, deployStart, deployDone := false, 0, false, false
	for _, st := range steps {
		switch st.Kind {
		case "claimed":
			claimed = true
		case "pr-merged":
			merged++
		case "deploy-start":
			deployStart = true
		case "deploy-done":
			deployDone = true
		}
	}
	var out []string
	if !claimed {
		out = append(out, "claimed")
	}
	if merged < 1 {
		out = append(out, "pr-policy")
	}
	if merged < 2 {
		out = append(out, "pr-docs")
	}
	if deployStart && !deployDone {
		out = append(out, "deploy-done")
	}
	return append(out, "done")
}

// buildROTimeline lays the steps out for the page; status is the card's status now.
func buildROTimeline(steps []TimelineStep, status string) roTimeline {
	tl := roTimeline{Status: status, Column: columnName(status), Terminal: finished(status),
		Outcome: roRun, Heading: "Perjalanan tugas", Since: "masuk backlog"}
	switch {
	case status == StatusDone:
		tl.Outcome = roDone
	case status == StatusFailed:
		tl.Outcome = roFail
	case tl.Terminal:
		tl.Outcome = roStop
	}
	var prev int64
	for i, st := range steps {
		rs := roStep{Index: i, Label: st.Label, Kind: st.Kind, State: "done", Column: st.Column, Time: roTime(st.At), Detail: st.Detail}
		if i > 0 && st.At > 0 && prev > 0 {
			rs.Delta = roDelta(st.At - prev)
		}
		if st.At > 0 {
			prev = st.At
		}
		if st.Kind == "failed" {
			rs.State = "failed"
		}
		tl.Steps = append(tl.Steps, rs)
	}
	tl.Done = len(tl.Steps)
	if !tl.Terminal {
		for k, l := range expectedAhead(steps) {
			st := "expected"
			if k == 0 {
				st = "active"
			}
			tl.Steps = append(tl.Steps, roStep{Index: len(tl.Steps), Label: roAheadWords[l], Kind: "expected", State: st, Column: "", Time: "", Delta: ""})
		}
	}
	tl.Total = len(tl.Steps)
	if tl.Total > 0 {
		tl.Percent = tl.Done * 100 / tl.Total
	}
	if tl.Terminal && status == StatusDone {
		tl.Percent = 100
	} else if tl.Terminal && tl.Percent > 95 {
		tl.Percent = 95 // a failed card never looks finished
	}
	if tl.Terminal && len(steps) > 1 && steps[0].At > 0 && steps[len(steps)-1].At >= steps[0].At {
		tl.Elapsed = roSpan(steps[len(steps)-1].At - steps[0].At)
	}
	return tl
}

// buildInboxTimeline is the journey of an inbox item: asked, answered or expired, and, for an item
// whose answer GAOS pushes, delivered. It is finished when the answer was delivered or given up on;
// an item another client asked is finished once it is no longer open, because that client polls.
func buildInboxTimeline(x ExternalItem) roTimeline {
	tl := roTimeline{Status: x.Status, Outcome: roRun, Heading: "Perjalanan pertanyaan", Since: "pertanyaan masuk"}
	var prev, last int64
	add := func(kind, label, state string, at int64, detail string) {
		rs := roStep{Index: len(tl.Steps), Label: label, Kind: kind, State: state, Detail: detail}
		if state == "done" || state == "failed" {
			rs.Time = roTime(at)
			if at > 0 && prev > 0 {
				rs.Delta = roDelta(at - prev)
			}
			if at > 0 {
				prev, last = at, at
			}
			tl.Done++
		}
		tl.Steps = append(tl.Steps, rs)
	}
	add("asked", "Pertanyaan masuk", "done", x.AskedAt, "")
	open := x.Status == ExtOpen
	switch x.Status {
	case ExtAnswered:
		add("answered", "Dijawab", "done", x.AnsweredAt, inboxAnswerDetail(x))
		tl.Steps[len(tl.Steps)-1].Note = x.Text
	case ExtExpired:
		add("expired", "Kedaluwarsa tanpa jawaban", "failed", x.AnsweredAt, "")
	default:
		open = true
		detail := ""
		if x.Deadline > 0 {
			detail = "batas " + pageTime(x.Deadline)
		}
		add("waiting", "Menunggu jawaban", "active", 0, detail)
	}
	pushed := effectiveAsker(x.QuestionPayload) == ClientQATools
	n := x.Delivery.Attempts
	switch {
	case !pushed:
		tl.Terminal = !open
	case open:
		add("expected", "Terkirim ke "+ExternalSource, "expected", 0, "")
	case x.Delivery.State == DeliveryDelivered:
		add("delivered", "Terkirim ke "+ExternalSource, "done", x.Delivery.LastAt, "")
		tl.Terminal = true
	case x.Delivery.State == DeliveryGaveUp:
		add("gave-up", "Gagal dikirim ke "+ExternalSource, "failed", x.Delivery.LastAt, fmt.Sprintf("%d percobaan", n))
		tl.Terminal = true
	default:
		detail := ""
		if n > 0 {
			detail = fmt.Sprintf("%d dari %d percobaan gagal", n, inboxMaxAttempts)
		}
		add("sending", "Menunggu terkirim ke "+ExternalSource, "active", 0, detail)
	}
	tl.Total = len(tl.Steps)
	tl.Percent = tl.Done * 100 / tl.Total
	if tl.Terminal {
		tl.Outcome = roDone
		if x.Status == ExtExpired || (pushed && x.Delivery.State == DeliveryGaveUp) {
			tl.Outcome = roFail
		}
		if tl.Outcome == roDone {
			tl.Percent = 100
		} else if tl.Percent > 95 {
			tl.Percent = 95 // a journey that ended badly never looks complete
		}
		if x.AskedAt > 0 && last >= x.AskedAt {
			tl.Elapsed = roSpan(last - x.AskedAt)
		}
	}
	return tl
}

// inboxAnswerDetail is what was answered and through what, for the answered step. A name is printed
// only for an answer by link, where the person typed it themselves; a back-office account never is.
func inboxAnswerDetail(x ExternalItem) string {
	what := x.OptionLabel()
	if x.Choice == ChoiceOther {
		what = "Jawaban sendiri"
	}
	how := ""
	switch a := x.AnsweredBy; {
	case !a.recorded():
	case a.Kind == SourceKindGAOS:
		how = "di GAOS"
	case a.Kind == SourceKindLink:
		how = "lewat tautan jawaban"
		if a.Actor != "" {
			how += " oleh " + a.Actor + " (nama tidak diverifikasi)"
		}
	case a.Client == ClientQATools:
		how = "lewat " + ExternalSource
	default:
		how = "lewat klien lain"
	}
	if what != "" && how != "" {
		return what + " · " + how
	}
	return what + how
}

// roTimelineFor answers the stepper of a policy task card or an inbox item, or (nil, nil) when the
// item has none.
func (s *server) roTimelineFor(ctx context.Context, p roTokenPayload) (*roTimeline, error) {
	if p.Kind == "inbox" {
		x, err := s.store.ExternalGet(ctx, p.ProductID, p.TargetID)
		if err != nil {
			return nil, err
		}
		tl := buildInboxTimeline(x)
		return &tl, nil
	}
	if p.Kind != "task" {
		return nil, nil
	}
	card, err := s.store.BoardCard(ctx, p.ProductID, p.TargetID)
	if err != nil {
		return nil, err
	}
	if !hasLabel(card.Labels, LabelSourcePolicy) {
		return nil, nil
	}
	steps, err := s.store.PolicyTimeline(ctx, p.ProductID, p.TargetID)
	if err != nil {
		return nil, err
	}
	tl := buildROTimeline(steps, card.Status)
	return &tl, nil
}

// handleReadOnlyTimeline serves GET /ro/{token}/timeline: the page's poll. GET only (the mux refuses the
// rest), no cookie, the same token and headers as the page.
func (s *server) handleReadOnlyTimeline(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", backOfficeCSP)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	key, ok := s.readonlyKey()
	if !ok {
		http.Error(w, "read-only links unavailable", http.StatusServiceUnavailable)
		return
	}
	payload, err := verifyROToken(key, strings.TrimSpace(r.PathValue("token")), time.Now().UTC())
	if err != nil {
		if errors.Is(err, errROExpired) {
			http.Error(w, "this read-only link has expired", http.StatusGone)
			return
		}
		http.Error(w, "read-only link not found", http.StatusNotFound)
		return
	}
	tl, err := s.roTimelineFor(r.Context(), payload)
	if err != nil && !errors.Is(err, ErrNotFound) {
		http.Error(w, "the timeline is unavailable, try again", http.StatusServiceUnavailable) // the page retries
		return
	}
	if err != nil || tl == nil {
		http.Error(w, "no timeline for this item", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(tl)
}

func init() {
	template.Must(roPageTmpl.New("tl").Parse(roTimelineHTML))
}

const roTimelineHTML = `<section class="tl" id="roTl" aria-labelledby="roTlH" data-terminal="{{if .Terminal}}1{{else}}0{{end}}" data-state="{{if eq .Outcome "fail"}}failed{{end}}">
<style>
  .tl { --ok: #6FB27A; --bad: #E0675C; margin: 18px 0 4px; padding-top: 16px; border-top: 1px solid var(--line-soft); }
  [data-theme="light"] .tl { --ok: #2F7D43; --bad: #B3372D; }
  .tl-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 12px; margin-bottom: 8px; }
  .tl-head h2 { font-size: 15px; margin: 0; color: var(--ink); }
  .tl-count { font-size: 12px; color: var(--ink-2); font-variant-numeric: tabular-nums; }
  .tl-state { font-size: 11px; font-weight: 600; line-height: 18px; padding: 0 7px; border-radius: 999px; border: 1px solid var(--brass); color: var(--brass); transition: color 150ms ease, background-color 150ms ease, border-color 150ms ease; }
  .tl-state[data-s="done"] { background: var(--ok); border-color: var(--ok); color: var(--panel); }
  .tl-state[data-s="fail"] { background: var(--bad); border-color: var(--bad); color: var(--panel); }
  .tl-state[data-s="stop"] { background: var(--ink-2); border-color: var(--ink-2); color: var(--panel); }
  .tl[data-stale] .tl-state { opacity: .5; }
  .tl[data-stale] .tl-step[data-state="active"] .tl-dot::after { animation: none; opacity: 0; }
  .tl-note { margin: 6px 0 0; padding: 6px 10px; border-left: 2px solid var(--line); background: var(--panel-2); border-radius: 0 6px 6px 0; font-size: 13px; line-height: 1.5; color: var(--ink); white-space: pre-wrap; overflow-wrap: anywhere; max-height: 14em; overflow: auto; }
  .tl-live { margin-left: auto; font-size: 11px; color: var(--ink-2); min-height: 1em; }
  @media (max-width: 520px) { .tl-live { margin-left: 0; flex: 1 0 100%; } .tl-live:empty { flex: 0 0 0; min-height: 0; } }
  .tl-bar { height: 4px; border-radius: 4px; background: var(--panel-2); border: 1px solid var(--line-soft); overflow: hidden; margin-bottom: 14px; }
  .tl-bar > span { display: block; height: 100%; background: var(--ok); transform-origin: left center; transform: scaleX(var(--p, 0)); transition: transform 300ms var(--ease-out); }
  .tl[data-state="failed"] .tl-bar > span { background: var(--bad); }
  .tl-list { list-style: none; margin: 0; padding: 0; }
  .tl-step { position: relative; display: grid; grid-template-columns: 14px 1fr; column-gap: 12px; padding: 0 0 16px; }
  .tl-step:last-child { padding-bottom: 0; }
  .tl-step::before { content: ""; position: absolute; left: 6px; top: 16px; bottom: -2px; width: 2px; background: var(--ok); opacity: .55; }
  .tl-step:last-child::before { display: none; }
  .tl-step[data-state="active"]::before, .tl-step[data-state="expected"]::before { background: none; border-left: 2px dashed var(--line); opacity: 1; width: 0; }
  .tl-dot { position: relative; width: 14px; height: 14px; margin-top: 2px; border-radius: 50%; border: 2px solid var(--ok); background: var(--ok); }
  .tl-step[data-state="expected"] .tl-dot { border-color: var(--line); background: transparent; }
  .tl-step[data-state="active"] .tl-dot { border-color: var(--brass); background: var(--panel); }
  .tl-step[data-state="failed"] .tl-dot { border-color: var(--bad); background: var(--bad); }
  .tl-step[data-state="active"] .tl-dot::after { content: ""; position: absolute; inset: -2px; border-radius: 50%; border: 2px solid var(--brass); animation: tlPulse 1.8s var(--ease-out) infinite; }
  .tl-body { min-width: 0; }
  .tl-row { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px 8px; }
  .tl-label { font-size: 14px; font-weight: 600; color: var(--ink); overflow-wrap: anywhere; transition: opacity 150ms ease; }
  .tl-step[data-state="expected"] .tl-label { color: var(--ink-3); font-weight: 500; }
  .tl-step[data-state="failed"] .tl-label { color: var(--bad); }
  .tl-chip { font-size: 11px; padding: 0 7px; line-height: 18px; border-radius: 999px; border: 1px solid var(--line-soft); background: var(--panel-2); color: var(--ink-2); text-transform: lowercase; }
  .tl-chip:empty { display: none; }
  .tl-meta { font-size: 12px; color: var(--ink-2); font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
  .tl-meta:empty { display: none; }
  .tl-delta { color: var(--brass); font-weight: 600; }
  .tl-fresh { animation: tlIn 240ms var(--ease-out) both; }
  .tl-first .tl-step { animation: tlIn 260ms var(--ease-out) both; animation-delay: calc(min(var(--i, 0), 9) * 50ms); }
  .tl-swap .tl-label { opacity: 0; }
  @keyframes tlIn { from { opacity: 0; transform: translateY(6px); } to { opacity: 1; transform: none; } }
  @keyframes tlPulse { 0% { transform: scale(1); opacity: .7; } 70%, 100% { transform: scale(1.9); opacity: 0; } }
  @media (prefers-reduced-motion: reduce) {
    .tl-first .tl-step, .tl-fresh { animation: none; }
    .tl-step[data-state="active"] .tl-dot::after { animation: none; opacity: .5; }
    .tl-bar > span, .tl-label, .tl-state { transition: none; }
  }
</style>
<div class="tl-head"><h2 id="roTlH">{{.Heading}}</h2><span class="tl-state" id="roTlState" data-s="{{.Outcome}}">{{.OutcomeWord}}</span><span class="tl-count" id="roTlCount" role="progressbar" aria-valuemin="0" aria-valuemax="{{.Total}}" aria-valuenow="{{.Done}}" aria-label="Kemajuan">Langkah {{.Done}} dari {{.Total}}</span><span class="tl-live" id="roTlLive" aria-live="polite"></span></div>
<div class="tl-bar" aria-hidden="true"><span id="roTlBar" style="--p:{{.Percent}}%"></span></div>
<ol class="tl-list tl-first" id="roTlList" aria-label="Langkah">
{{range .Steps}}<li class="tl-step" data-state="{{.State}}" data-label="{{.Label}}" data-detail="{{.Detail}}" data-note="{{.Note}}" style="--i:{{.Index}}"><span class="tl-dot" aria-hidden="true"></span><div class="tl-body"><div class="tl-row"><span class="tl-label">{{.Label}}</span><span class="tl-chip">{{.Column}}</span></div><div class="tl-meta">{{if .Time}}<time>{{.Time}}</time>{{end}}{{if .Delta}} · <span class="tl-delta">{{.Delta}}</span>{{end}}{{if .Detail}}{{if or .Time .Delta}} · {{end}}{{.Detail}}{{end}}</div>{{if .Note}}<p class="tl-note">{{.Note}}</p>{{end}}</div></li>
{{end}}</ol>
{{if .Elapsed}}<p class="tl-meta" id="roTlElapsed" style="margin:12px 0 0">Total waktu: {{.Elapsed}} sejak {{.Since}}</p>{{end}}
<script nonce="{{.Nonce}}">
(function(){
  var root = document.getElementById("roTl"), list = document.getElementById("roTlList");
  if (!root || !list || !window.fetch) return;
  var live = document.getElementById("roTlLive"), count = document.getElementById("roTlCount");
  var bar = document.getElementById("roTlBar"), stat = document.getElementById("roStatus"), chip = document.getElementById("roTlState");
  var url = location.pathname.replace(/\/+$/, "") + "/timeline";
  // A visible tab polls fast, and slowly once nothing has changed for a while. A hidden tab polls slowly,
  // and more slowly still once it has been hidden for long; the browser may delay a hidden tab further.
  var FAST = 4000, SLOW = 30000, IDLE = 300000, QUIET = 600000, HIDDEN_MAX = 1800000;
  var WORDS = {run: "Berjalan", done: "Selesai", fail: "Gagal", stop: "Dibatalkan"};
  var SAID = {done: "Selesai", fail: "Selesai dengan kegagalan", stop: "Dibatalkan"}, MARK = {done: "\u2713 ", fail: "\u2715 "};
  var timer = null, gen = 0, errWait = 0, changedAt = Date.now(), hiddenAt = Date.now();
  var over = root.getAttribute("data-terminal") === "1";
  function sigOf(d) { return d.steps.map(function(s){ return s.label + "|" + s.state + "|" + s.time + "|" + s.delta + "|" + (s.detail || "") + "|" + (s.note || ""); }).join("~") + "#" + d.outcome + "#" + d.status; }
  var sig = sigOf({steps: [].map.call(list.children, function(li){
    var d = li.querySelector(".tl-delta"), t = li.querySelector("time");
    return {label: li.getAttribute("data-label"), state: li.getAttribute("data-state"), time: t ? t.textContent : "", delta: d ? d.textContent : "", detail: li.getAttribute("data-detail") || "", note: li.getAttribute("data-note") || ""};
  }), outcome: chip ? chip.getAttribute("data-s") : "", status: stat ? stat.textContent : ""});
  function mk() {
    var li = document.createElement("li"); li.className = "tl-step tl-fresh";
    li.innerHTML = '<span class="tl-dot" aria-hidden="true"></span><div class="tl-body"><div class="tl-row"><span class="tl-label"></span><span class="tl-chip"></span></div><div class="tl-meta"></div></div>';
    return li;
  }
  function fill(li, s) {
    li.setAttribute("data-state", s.state); li.setAttribute("data-label", s.label); li.setAttribute("data-detail", s.detail || ""); li.setAttribute("data-note", s.note || "");
    var lab = li.querySelector(".tl-label"), chipEl = li.querySelector(".tl-chip"), meta = li.querySelector(".tl-meta");
    if (lab.textContent !== s.label) lab.textContent = s.label;
    chipEl.textContent = s.column || "";
    meta.textContent = "";
    if (s.time) { var t = document.createElement("time"); t.textContent = s.time; meta.appendChild(t); }
    if (s.delta) { meta.appendChild(document.createTextNode(" · ")); var d = document.createElement("span"); d.className = "tl-delta"; d.textContent = s.delta; meta.appendChild(d); }
    if (s.detail) meta.appendChild(document.createTextNode((s.time || s.delta ? " · " : "") + s.detail));
    var note = li.querySelector(".tl-note");
    if (s.note) { if (!note) { note = document.createElement("p"); note.className = "tl-note"; meta.parentNode.appendChild(note); } note.textContent = s.note; }
    else if (note) note.parentNode.removeChild(note);
  }
  function render(d) {
    list.classList.remove("tl-first");
    var have = [].slice.call(list.children);
    d.steps.forEach(function(s, i) {
      var li = have[i];
      if (!li) { li = mk(); list.appendChild(li); }
      else if (li.getAttribute("data-label") !== s.label) { // a placeholder became a real step: cross-fade the text only
        li.classList.add("tl-swap");
        setTimeout(function() { fill(li, s); li.classList.remove("tl-swap"); }, 150);
        return;
      }
      fill(li, s);
    });
    while (list.children.length > d.steps.length) list.removeChild(list.lastChild);
    count.textContent = "Langkah " + d.done + " dari " + d.total;
    count.setAttribute("aria-valuenow", d.done); count.setAttribute("aria-valuemax", d.total);
    bar.style.setProperty("--p", d.percent + "%");
    root.setAttribute("data-state", d.outcome === "fail" ? "failed" : "");
    if (chip) { chip.setAttribute("data-s", d.outcome); chip.textContent = WORDS[d.outcome] || WORDS.run; }
    if (stat && stat.textContent !== d.status) stat.textContent = d.status;
    if (d.status && d.status !== "open" && window.roAnswerClose) window.roAnswerClose(d.status);
    var el = document.getElementById("roTlElapsed");
    if (d.elapsed) { if (!el) { el = document.createElement("p"); el.id = "roTlElapsed"; el.className = "tl-meta"; el.style.margin = "12px 0 0"; root.insertBefore(el, list.nextSibling); } el.textContent = "Total waktu: " + d.elapsed + " sejak " + (d.since || ""); }
  }
  function finish(d) { // once: the tab and a screen reader learn that it ended
    over = true; root.setAttribute("data-terminal", "1");
    if (MARK[d.outcome] && document.title.indexOf(MARK[d.outcome]) !== 0) document.title = MARK[d.outcome] + document.title;
    live.textContent = SAID[d.outcome] || "";
  }
  function next() {
    if (timer) clearTimeout(timer); timer = null;
    if (over) return;
    var now = Date.now();
    var wait = document.hidden ? (now - hiddenAt > HIDDEN_MAX ? IDLE : SLOW) : (now - changedAt > QUIET ? SLOW : FAST);
    timer = setTimeout(tick, Math.max(errWait, wait));
  }
  function tick() {
    if (timer) clearTimeout(timer); timer = null;
    if (over) return;
    var g = ++gen; // an answer to an older request is dropped, so there is only ever one loop
    fetch(url, {cache: "no-store", credentials: "omit", headers: {Accept: "application/json"}}).then(function(r) {
      if (g !== gen) throw "old";
      if (r.status === 410) { live.textContent = "Tautan kedaluwarsa"; throw "stop"; }
      if (r.status === 404) { live.textContent = "Tautan tidak lagi tersedia"; throw "stop"; }
      if (!r.ok) throw new Error("http");
      return r.json();
    }).then(function(d) {
      if (g !== gen) return;
      errWait = 0; live.textContent = "";
      var s = sigOf(d); if (s !== sig) { sig = s; changedAt = Date.now(); render(d); }
      if (d.terminal) finish(d); else next();
    }).catch(function(e) {
      if (e === "old" || g !== gen) return;
      if (e === "stop") { over = true; root.setAttribute("data-stale", "1"); if (window.roAnswerClose) window.roAnswerClose("gone"); return; } // the page no longer watches: it must not look as if it does
      live.textContent = "Tidak terhubung · mencoba lagi"; errWait = Math.min(Math.max(errWait, FAST) * 2, SLOW);
      next();
    });
  }
  document.addEventListener("visibilitychange", function() {
    if (over) return;
    if (document.hidden) { hiddenAt = Date.now(); next(); } else tick();
  });
  next();
})();
</script>
</section>`
