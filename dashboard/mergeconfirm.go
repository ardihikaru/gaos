package main

// The merge confirmation page (D-132, docs/designs/merged-pr-task-status.md §5.4-§5.7): a public page
// a signed-out developer opens from WhatsApp. The token travels only in the URL fragment: GET /m
// is a static shell that never sees it; its script posts the token in a body to /m/look (the state,
// read-only) and /m/act (accept or reject, once). Only the token's SHA-256 is stored.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	confirmBodyMax    = 1 << 10 // §5.4: 1 KiB, token and action only
	confirmPerMinute  = 30      // §5.7, per source
	confirmSources    = 10_000  // the limiter's table
	confirmAcceptTime = 25 * time.Second
	confirmCSP        = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; " +
		"connect-src 'self'; base-uri 'self'; form-action 'none'; frame-ancestors 'none'"
)

var confirmTokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// confirmLimiter is §5.7: a per-source count in a one-minute window, the table bounded.
type confirmLimiter struct {
	mu     sync.Mutex
	window time.Time
	counts map[string]int
	now    func() time.Time
}

func (l *confirmLimiter) allow(source string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.now != nil {
		now = l.now()
	}
	if l.counts == nil || now.Sub(l.window) >= time.Minute {
		l.window, l.counts = now, map[string]int{}
	}
	if _, ok := l.counts[source]; !ok && len(l.counts) >= confirmSources {
		l.window, l.counts = now, map[string]int{} // full: the oldest window goes
	}
	l.counts[source]++
	return l.counts[source] <= confirmPerMinute
}

func (s *server) logf(f string, a ...any) { log.Printf(f, a...) }

// confirmHeaders are every /m answer's headers (§5.4): the strict CSP replaces the gate's.
func confirmHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Content-Security-Policy", confirmCSP)
}

// ConfirmShell is the static page's data.
type ConfirmShell struct{ Prefix string }

// ConfirmFrag is one state fragment (§5.5). Every value is rendered by html/template.
type ConfirmFrag struct {
	State      string // unknown expired busy cooling used valid done refused released error rejected replay limited
	Message    string
	PRRef      string
	PRTitle    string
	PRAuthor   string
	PRURL      string
	MergedAt   string
	TaskCode   string
	TaskTitle  string
	TaskURL    string
	PersonName string
	ValidUntil string
	When       string
}

func (s *server) handleConfirmShell(w http.ResponseWriter, r *http.Request) {
	confirmHeaders(w)
	s.rend.Render(w, http.StatusOK, "confirm", ConfirmShell{Prefix: sitePrefix(r)})
}

// confirmForm reads the body (capped) and checks the token's shape; ok false has answered already.
func (s *server) confirmForm(w http.ResponseWriter, r *http.Request, wantAction bool) (token, action string, ok bool) {
	confirmHeaders(w)
	if !s.confirmLimit.allow(jenkinsSource(r)) {
		s.rend.Render(w, http.StatusTooManyRequests, "confirm-frag", ConfirmFrag{State: "limited"})
		return "", "", false
	}
	r.Body = http.MaxBytesReader(w, r.Body, confirmBodyMax)
	if err := r.ParseForm(); err != nil {
		s.rend.Render(w, http.StatusBadRequest, "confirm-frag", ConfirmFrag{State: "unknown"})
		return "", "", false
	}
	token, action = r.PostForm.Get("token"), r.PostForm.Get("action")
	if !confirmTokenShape.MatchString(token) || (wantAction && action != "accept" && action != "reject") {
		s.rend.Render(w, http.StatusBadRequest, "confirm-frag", ConfirmFrag{State: "unknown"})
		return "", "", false
	}
	return token, action, true
}

// handleConfirmLook is POST /m/look: the state, read-only, no outbound call.
func (s *server) handleConfirmLook(w http.ResponseWriter, r *http.Request) {
	token, _, ok := s.confirmForm(w, r, false)
	if !ok {
		return
	}
	row, err := s.store.MergeConfirmByHash(r.Context(), confirmHashOf(token))
	if err != nil {
		s.confirmLookupFailed(w, err)
		return
	}
	frag := s.confirmFragOf(r.Context(), row, confirmStateOf(row, time.Now()))
	code := http.StatusOK
	if frag.State == "expired" {
		code = http.StatusGone
	}
	s.rend.Render(w, code, "confirm-frag", frag)
}

func (s *server) confirmLookupFailed(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		s.rend.Render(w, http.StatusNotFound, "confirm-frag", ConfirmFrag{State: "unknown"})
		return
	}
	s.rend.Render(w, http.StatusServiceUnavailable, "confirm-frag", ConfirmFrag{State: "replay"})
}

// confirmZone is how a person reads a time on the page.
var confirmZone = func() *time.Location {
	if l, err := time.LoadLocation("Asia/Jakarta"); err == nil {
		return l
	}
	return time.FixedZone("WIB", 7*3600)
}()

func confirmTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).In(confirmZone).Format("2 Jan 2006, 15:04 MST")
}

// confirmFragOf is §5.5's fragment for a row in a state.
func (s *server) confirmFragOf(ctx context.Context, row PullRequest, st ConfirmState) ConfirmFrag {
	ct := confirmTaskOf(row.ConfirmTask)
	owner, repo, _ := ghOwnerRepo(row.Repo)
	f := ConfirmFrag{PRRef: prSelfRef(row), PRTitle: row.Title, PRAuthor: row.Author, PRURL: githubPRURL(owner, repo, row.Number),
		MergedAt: confirmTime(row.FinalAt), TaskCode: ct.Code, TaskTitle: ct.Title, TaskURL: ct.URL,
		ValidUntil: confirmTime(row.ConfirmExpires)}
	switch st {
	case ConfirmExpired:
		f.State, f.When = "expired", confirmTime(row.ConfirmExpires)
	case ConfirmBusy:
		f.State = "busy"
	case ConfirmCooling:
		f.State = "cooling"
	case ConfirmUsed:
		f.State, f.When = "used", confirmTime(row.ConfirmUsedAt)
		f.Message = confirmOutcomeText(row.ConfirmOutcome, ct.Code)
	default:
		f.State = "valid"
		f.PersonName = "the pull request's author"
		if c, ok := s.tracker.conn(ct.Conn); ok && row.ConfirmPerson != "" {
			if p, ok := c.people.person(row.ConfirmPerson); ok && strings.TrimSpace(p.Name) != "" {
				f.PersonName = p.Name
			}
		}
	}
	return f
}

// confirmOutcomeText is the "used" fragment's sentence (§5.5).
func confirmOutcomeText(outcome, code string) string {
	switch {
	case outcome == "accepted:recorded":
		return code + " is development-done and its deployment status is MERGED."
	case outcome == "accepted:already":
		return "Nothing to do: " + code + " was already further along."
	case strings.HasPrefix(outcome, "refused:"):
		return "The task tracker refused: " + strings.TrimPrefix(outcome, "refused:") + "."
	case outcome == confirmRejected:
		return "Rejected. Nothing was changed in the task tracker."
	case outcome == MergeExpired:
		return "This link expired before anyone answered."
	}
	return "This link was already used."
}

// handleConfirmAct is POST /m/act: the one use (§5.6).
func (s *server) handleConfirmAct(w http.ResponseWriter, r *http.Request) {
	token, action, ok := s.confirmForm(w, r, true)
	if !ok {
		return
	}
	now := time.Now()
	before, _ := s.store.MergeConfirmByHash(r.Context(), confirmHashOf(token))
	row, st, _, err := s.store.UseMergeConfirm(r.Context(), confirmHashOf(token), action, now)
	if err != nil {
		s.confirmLookupFailed(w, err)
		return
	}
	if st != ConfirmValid {
		frag := s.confirmFragOf(r.Context(), row, st)
		code := http.StatusOK
		if frag.State == "expired" {
			code = http.StatusGone
		}
		s.rend.Render(w, code, "confirm-frag", frag)
		return
	}
	ct := confirmTaskOf(before.ConfirmTask)
	source := jenkinsSource(r)
	if action == "reject" {
		s.confirmVoid(row, before.ConfirmPerson, ct)
		s.logf("merge confirm: %s rejected from %s", prSelfRef(row), source)
		s.rend.Render(w, http.StatusOK, "confirm-frag", ConfirmFrag{State: "rejected", PRRef: prSelfRef(row), TaskCode: ct.Code})
		return
	}
	frag := s.confirmAccept(r.Context(), row, before.ConfirmPerson, ct, now)
	s.logf("merge confirm: %s accepted from %s: %s", prSelfRef(row), source, frag.State)
	s.rend.Render(w, http.StatusOK, "confirm-frag", frag)
}

// confirmVoid voids the tracker's nonce after a reject, best effort; GAOS does not wait for it.
func (s *server) confirmVoid(row PullRequest, person string, ct confirmTask) {
	if s.tracker == nil || ct.Nonce == "" {
		return
	}
	c, ok := s.tracker.conn(ct.Conn)
	if !ok || c.cl == nil {
		return
	}
	owner, repo, _ := ghOwnerRepo(row.Repo)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), trCallTimeout)
		defer cancel()
		_, _ = c.cl.recordMerge(ctx, ct.Code, ct.Product, githubPRURL(owner, repo, row.Number), person, false, ct.Nonce, trCallTimeout)
	}()
}

// confirmAccept is §5.6's accept: the binding, readiness, a fresh re-check, the call, the finishing
// write, and T1 to the person's own number.
func (s *server) confirmAccept(reqCtx context.Context, row PullRequest, person string, ct confirmTask, now time.Time) ConfirmFrag {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(reqCtx), confirmAcceptTime)
	defer cancel()
	base := ConfirmFrag{PRRef: prSelfRef(row), TaskCode: ct.Code, TaskTitle: ct.Title, TaskURL: ct.URL}
	finish := func(note, outcome string) ConfirmFrag {
		patch := MergePatch{IfNote: MergeConfirm, Note: note, Outcome: outcome, ClearPerson: true, DropNonce: true}
		if _, err := s.store.SetMergeState(ctx, row.ProductID, row.Key, patch); errors.Is(err, errMergeConflict) {
			if cur, err := s.store.MergeConfirmByHash(ctx, row.ConfirmHash); err == nil {
				patch.IfNote = cur.MergeNote
				if _, err := s.store.SetMergeState(ctx, row.ProductID, row.Key, patch); err == nil {
					s.logf("merge confirm: outcome written over %s", cur.MergeNote)
				}
			}
		}
		f := base
		switch {
		case outcome == "accepted:recorded":
			f.State, f.Message = "done", ct.Code+" is development-done and its deployment status is MERGED."
		case outcome == "accepted:already":
			f.State, f.Message = "done", "Nothing to do: "+ct.Code+" is already further along."
		default:
			f.State, f.Message = "refused", confirmOutcomeText(outcome, ct.Code)
		}
		return f
	}
	refused := func(reason string) ConfirmFrag { return finish(MergeRefused, "refused:"+reason) }
	release := func() ConfirmFrag {
		_, _ = s.store.SetMergeState(ctx, row.ProductID, row.Key, MergePatch{IfNote: MergeConfirm, ClearUsed: true,
			Outcome: confirmReleased + strconv.FormatInt(now.Unix(), 10)})
		f := base
		f.State = "released"
		return f
	}
	if s.tracker == nil {
		return refused("the task tracker is no longer connected")
	}
	m, err := s.store.Master(ctx, row.ProductID)
	if err != nil {
		return release()
	}
	b, ok := s.tracker.binding(m)
	if !ok || !templateProducts()[m.ID] {
		return refused("the task tracker is no longer connected")
	}
	if b.Connection != ct.Conn || b.ProductCode != ct.Product {
		return refused("the product's task-tracker binding changed")
	}
	c, ok := s.tracker.conn(ct.Conn)
	if !ok || c.cl == nil || !c.allows(m.ID, b.ProductCode) {
		return refused("the task tracker is no longer connected")
	}
	if c.cl.devDoneOff(now) {
		return refused("the task tracker does not accept confirmations from GAOS")
	}
	if paused, _ := c.cl.mergePaused(now); paused || c.cl.breaker() != "" {
		return release()
	}
	if dir := c.people.snapshot(); !dir.Loaded || dir.LastErr != "" {
		return release()
	}
	chk, err := s.tracker.check(ctx, c, b, ct.Code, true)
	switch {
	case err != nil || chk.Result == "unchecked":
		return release()
	case chk.Result == "unknown":
		return refused("the task tracker does not know task " + ct.Code)
	case len(chk.Assignees) > 0 && !containsString(chk.Assignees, person):
		return refused("you are no longer assigned to the task")
	}
	owner, repo, _ := ghOwnerRepo(row.Repo)
	a, err := c.cl.recordMerge(ctx, ct.Code, ct.Product, githubPRURL(owner, repo, row.Number), person, true, ct.Nonce, trCallTimeout)
	var f ConfirmFrag
	switch {
	case errors.Is(err, errTrackerNoDevDone), errors.Is(err, errTrackerNoMerge), errors.Is(err, errTrackerAuth):
		return refused("the task tracker does not accept confirmations from GAOS")
	case errors.Is(err, errTrackerNotFound):
		return refused("the task tracker does not know task " + ct.Code)
	case errors.Is(err, errTrackerInvalid):
		return refused("the task tracker refused the request as invalid")
	case errors.Is(err, errTrackerUnchecked):
		return refused("the task tracker's answer could not be read")
	case err != nil:
		return release()
	case a.Outcome == mergeOutcomeRecorded:
		f = finish(MergeRecorded, "accepted:recorded")
		s.confirmTellPerson(ctx, row, c, person, ct, mergeT1, "")
	case a.Outcome == mergeOutcomeAlready:
		f = finish(MergeAlready, "accepted:already")
		s.confirmTellPerson(ctx, row, c, person, ct, mergeT1Already, mergeClean(a.Label))
	default:
		reason := mergeClean(a.Reason)
		if reason == "" {
			reason = "the task tracker refused"
		}
		f = refused(reason)
	}
	return f
}

// confirmTellPerson sends T1 (or T1′) after an accept to the person's own tracker number, with the
// undo hint; with no usable number the bell keeps the line and the log names the alias (§5.6).
func (s *server) confirmTellPerson(ctx context.Context, row PullRequest, c *trackerConn, person string, ct confirmTask, kind int, label string) {
	if s.nt == nil {
		return
	}
	owner, repo, ok := ghOwnerRepo(row.Repo)
	if !ok {
		return
	}
	ref := prSelfRef(row)
	hint := " If this was not you, ask your task controller to undo it in the task tracker."
	bell := mergeSentence(kind, ref, ct.Code, "", label, false) + "."
	wa := mergeSentence(kind, ref, ct.Code, ct.URL, mergeDefang(label), true) + "." + hint
	p, ok := c.people.person(person)
	if !ok || !p.usable() {
		s.nt.RaiseMerged(ctx, row.ProductID, owner, repo, row.Number, row.TaskID, bell)
		s.logf("merge confirm: %s has no usable number; the bell keeps the line", "ext:"+sanitizeIDPart(p.Username))
		return
	}
	_ = s.nt.NotifyPRLink(ctx, row.ProductID, owner, repo, row.Number, row.TaskID, bell, wa, p.jid(), "ext:"+sanitizeIDPart(p.Username))
}
