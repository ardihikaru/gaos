package main

// The merge write-back (D-132, docs/designs/merged-pr-task-status.md §4-§5.1). AdvancePullRequest
// marks a merged review row that names a task "pending", its code frozen (pullrequests.go). Here,
// on every poll pass, the sweep maintains the live confirmations, then takes each wait (the pending
// rows of one product and code) once no sibling pull request is open: it confirms the code and the
// author's assignment with a fresh GetTask, calls RecordMerge once, records the outcome on the wait's
// carrier and tells its author -- never a group. A task in development gets a one-time confirmation
// link (mergeconfirm.go serves it).

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	mergeCallBudget = 5               // tracker calls per pass (§4.2 Budget)
	mergeRetryAfter = 5 * time.Minute // a started wait that stays pending
	mergeGiveUp     = 24 * time.Hour  // after the wait became ready
	mergeMintStale  = 2 * time.Minute // a mint whose send never finished
	mergeMaxOthers  = 3               // pull requests named after the carrier's
	mergeTextRunes  = 200             // one tracker value in a line
)

// mergeWaitMem is what the sweep remembers about a wait between passes; lost on restart.
type mergeWaitMem struct {
	next   time.Time
	reason string
}

// mergeWait is the pending rows of one product and frozen code.
type mergeWait struct {
	product, code string
	rows          []PullRequest
	carrier       PullRequest
	ready         int64 // the newest FinalAt among its rows and its final siblings
}

func (w mergeWait) key() string { return w.product + "|" + w.code }

// mergeSweep is §4.2.
func (p *fixPRPoller) mergeSweep(ctx context.Context, products []string, now time.Time) {
	if p.tracker == nil {
		return
	}
	budget := mergeCallBudget
	for _, pid := range products {
		if ctx.Err() != nil {
			return
		}
		rows, err := p.st.PullRequests(ctx, pid)
		if err != nil {
			continue
		}
		if p.mergeMaintain(ctx, rows, now) {
			if rows, err = p.st.PullRequests(ctx, pid); err != nil {
				continue
			}
		}
		for _, w := range p.mergeWaits(pid, rows) {
			if ctx.Err() != nil {
				return
			}
			p.mergeOne(ctx, w, rows, now, &budget)
		}
	}
}

// mergeWaits groups the product's pending rows by frozen code, after handling every codechanged
// row on its own; oldest ready time first.
func (p *fixPRPoller) mergeWaits(pid string, rows []PullRequest) []mergeWait {
	by := map[string]*mergeWait{}
	for _, r := range rows {
		if r.Kind != PRKindReview || r.MergeCode == "" {
			continue
		}
		if r.MergeNote != MergePending && r.MergeNote != MergeCodeChanged {
			continue
		}
		k := r.MergeCode
		if r.MergeNote == MergeCodeChanged {
			k = "\x00" + r.Key // alone
		}
		w := by[k]
		if w == nil {
			w = &mergeWait{product: pid, code: r.MergeCode}
			by[k] = w
		}
		w.rows = append(w.rows, r)
	}
	out := make([]mergeWait, 0, len(by))
	for _, w := range by {
		sort.Slice(w.rows, func(i, j int) bool {
			if w.rows[i].FinalAt != w.rows[j].FinalAt {
				return w.rows[i].FinalAt > w.rows[j].FinalAt
			}
			return w.rows[i].Key < w.rows[j].Key
		})
		w.carrier = w.rows[0]
		w.ready = w.carrier.FinalAt
		for _, s := range rows {
			if isSibling(s, w.code) && prFinal(s.State) && s.FinalAt > w.ready {
				w.ready = s.FinalAt
			}
		}
		out = append(out, *w)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ready != out[j].ready {
			return out[i].ready < out[j].ready
		}
		return out[i].carrier.Key < out[j].carrier.Key
	})
	return out
}

// isSibling is §0's sibling test: a review row naming the code by its current code or its bundle.
func isSibling(r PullRequest, code string) bool {
	return r.Kind == PRKindReview && (r.TaskCode == code || r.BundleKey == "task:"+code)
}

// mergeMaintain is step 0: interrupted mints are cleared, expired confirmations finished. It reports
// whether it wrote anything.
func (p *fixPRPoller) mergeMaintain(ctx context.Context, rows []PullRequest, now time.Time) bool {
	wrote := false
	for _, r := range rows {
		if r.ConfirmHash == "" {
			continue
		}
		switch r.MergeNote {
		case MergeMinting:
			if now.Sub(time.Unix(r.ConfirmExpires, 0).Add(-confirmTTL)) > mergeMintStale {
				if _, err := p.st.SetMergeState(ctx, r.ProductID, r.Key, MergePatch{IfNote: MergeMinting, Note: MergePending, ClearConfirm: true}); err == nil {
					p.logf("merge write-back: an interrupted confirmation of %s was cleared", prSelfRef(r))
					wrote = true
				}
			}
		case MergeConfirm:
			stuck := r.ConfirmOutcome == confirmAccepting && now.Sub(time.Unix(r.ConfirmUsedAt, 0)) >= confirmBusyFor
			if now.Unix() < r.ConfirmExpires || (r.ConfirmUsedAt != 0 && !stuck) {
				continue
			}
			if _, err := p.st.SetMergeState(ctx, r.ProductID, r.Key, MergePatch{IfNote: MergeConfirm, Note: MergeExpired,
				Outcome: MergeExpired, ClearPerson: true, DropNonce: true}); err == nil {
				wrote = true
				ct := confirmTaskOf(r.ConfirmTask)
				p.mergeTell(ctx, r, nil, ct.Code, ct.URL, mergeT3, "nobody confirmed within 24 hours")
			}
		}
	}
	return wrote
}

// mergeOne takes one wait through §4.2 steps 1-6.
func (p *fixPRPoller) mergeOne(ctx context.Context, w mergeWait, rows []PullRequest, now time.Time, budget *int) {
	c := w.carrier
	others := w.rows[1:]
	if c.MergeNote == MergeCodeChanged {
		p.mergeFinish(ctx, w, MergeCodeChanged, MergeRefused, nil)
		p.mergeTell(ctx, c, nil, w.code, "", mergeT3, "the task code changed when the pull request merged; nothing recorded")
		return
	}
	mem := p.mergeMem(w.key())
	// Step 2: wait for siblings (no limit: ruling (e)).
	for _, s := range rows {
		if s.Key == c.Key || !isSibling(s, w.code) || prFinal(s.State) {
			continue
		}
		if now.Sub(time.Unix(s.OpenedAt, 0)) < time.Duration(pullRequestPollSeconds)*time.Second {
			p.mergeRemember(w.key(), time.Time{}, "waiting for another pull request")
			return
		}
	}
	// Step 3: give up a day after the wait became ready.
	if now.Sub(time.Unix(w.ready, 0)) > mergeGiveUp {
		reason := mem.reason
		if reason == "" {
			reason = "unknown"
		}
		if !p.mergeFinish(ctx, w, MergePending, MergeSkipped, nil) {
			return
		}
		text := "GAOS could not record it within 24 hours (" + reason + ")"
		if reason == "nomerge" || reason == "credential refused" {
			p.mergeBell(ctx, c, w.code, others, text)
		} else {
			p.mergeTell(ctx, c, others, w.code, "", mergeT3, text)
		}
		return
	}
	if now.Before(mem.next) {
		return
	}
	if *budget < 2 {
		return
	}
	// Step 4: readiness, the code, the author.
	m, err := p.st.Master(ctx, w.product)
	if err != nil {
		return
	}
	l := p.tracker
	b, ok := l.binding(m)
	if !ok || !templateProducts()[m.ID] {
		p.mergeFinish(ctx, w, MergePending, MergeOff, nil)
		return
	}
	conn, ok := l.conn(b.Connection)
	if !ok || conn.cl == nil || !conn.allows(m.ID, b.ProductCode) {
		p.mergeFinish(ctx, w, MergePending, MergeOff, nil)
		return
	}
	pending := func(reason string) { p.mergeRemember(w.key(), now.Add(mergeRetryAfter), reason) }
	if br := conn.cl.breaker(); br != "" {
		pending("task tracker unavailable")
		return
	}
	if paused, why := conn.cl.mergePaused(now); paused {
		pending(why)
		return
	}
	if dir := conn.people.snapshot(); !dir.Loaded || dir.LastErr != "" {
		pending("task tracker directory not loaded")
		return
	}
	*budget--
	chk, err := l.check(ctx, conn, b, w.code, true)
	switch {
	case err != nil || chk.Result == "unchecked":
		pending("task tracker unavailable")
		return
	case chk.Result == "unknown":
		if p.mergeFinish(ctx, w, MergePending, MergeUnknown, nil) && c.Alerted != alertUnknownTask {
			p.mergeTell(ctx, c, others, w.code, "", mergeT3, "the task tracker does not know task "+w.code)
		}
		return
	}
	link := conn.cfg.taskLink(chk.URL)
	person, ok := conn.people.login(c.Author)
	if !ok {
		if p.mergeFinish(ctx, w, MergePending, MergeRefused, nil) {
			p.mergeTell(ctx, c, others, w.code, link, mergeT3, "the author has no linked account in the task tracker")
		}
		return
	}
	if len(chk.Assignees) > 0 && !containsString(chk.Assignees, person.ID) {
		if p.mergeFinish(ctx, w, MergePending, MergeRefused, nil) {
			p.mergeTell(ctx, c, others, w.code, link, mergeT3, "the author is not assigned to the task")
		}
		return
	}
	// Step 5: a live link for this task and person covers the wait.
	for _, r := range rows {
		if r.MergeNote == MergeConfirm && r.MergeCode == w.code && r.ConfirmHash != "" && r.ConfirmPerson == person.ID &&
			now.Unix() < r.ConfirmExpires {
			for _, x := range w.rows {
				_, _ = p.st.SetMergeState(ctx, x.ProductID, x.Key, MergePatch{IfNote: MergePending, Note: MergeGrouped})
			}
			return
		}
	}
	// Step 6: the call.
	owner, repo, _ := ghOwnerRepo(c.Repo)
	*budget--
	a, err := conn.cl.recordMerge(ctx, w.code, b.ProductCode, githubPRURL(owner, repo, c.Number), person.ID, false, "", trCallTimeout)
	if a.Task.URL != "" {
		if l2 := conn.cfg.taskLink(a.Task.URL); l2 != "" {
			link = l2
		}
	}
	switch {
	case errors.Is(err, errTrackerNotFound):
		if p.mergeFinish(ctx, w, MergePending, MergeUnknown, nil) && c.Alerted != alertUnknownTask {
			p.mergeTell(ctx, c, others, w.code, "", mergeT3, "the task tracker does not know task "+w.code)
		}
	case errors.Is(err, errTrackerInvalid):
		if p.mergeFinish(ctx, w, MergePending, MergeRefused, nil) {
			p.mergeTell(ctx, c, others, w.code, link, mergeT3, "the task tracker refused the request as invalid")
		}
	case errors.Is(err, errTrackerUnchecked):
		p.mergeFinish(ctx, w, MergePending, MergeUnchecked, nil)
		p.logf("merge write-back: the task tracker's answer for %s could not be read", prSelfRef(c))
	case err != nil:
		reason := "task tracker unavailable"
		if paused, why := conn.cl.mergePaused(now); paused && why != "" {
			reason = why
		}
		pending(reason)
	case a.Outcome == mergeOutcomeRecorded:
		if p.mergeFinish(ctx, w, MergePending, MergeRecorded, nil) {
			p.mergeTell(ctx, c, others, w.code, link, mergeT1, "")
		}
	case a.Outcome == mergeOutcomeAlready:
		if p.mergeFinish(ctx, w, MergePending, MergeAlready, nil) {
			p.mergeTell(ctx, c, others, w.code, link, mergeT1Already, a.Label)
		}
	case a.Outcome == mergeOutcomeRefused:
		reason := mergeClean(a.Reason)
		if reason == "" {
			reason = "the task tracker refused"
		}
		if p.mergeFinish(ctx, w, MergePending, MergeRefused, nil) {
			p.mergeTell(ctx, c, others, w.code, link, mergeT3, reason)
		}
	case a.Outcome == mergeOutcomeNeedsDevDone:
		p.mergeMint(ctx, w, conn, b, person, a, link)
	}
}

// mergeMint is §5.1: the preconditions, the token, the store first, the send.
func (p *fixPRPoller) mergeMint(ctx context.Context, w mergeWait, conn *trackerConn, b ThirdPartyLink, person trPerson,
	a trMergeAnswer, link string) {
	c, others := w.carrier, w.rows[1:]
	nt := p.alert.nt
	refuse := func(reason string) {
		if p.mergeFinish(ctx, w, MergePending, MergeRefused, nil) {
			p.mergeTell(ctx, c, others, w.code, link, mergeT3, reason)
		}
	}
	switch {
	case nt == nil || !strings.HasPrefix(nt.publicURL, "https://"):
		refuse("GAOS has no public https address to link to")
		return
	case nt.wa == nil || !nt.wa.covers(w.product):
		refuse("WhatsApp is not available to send the confirmation link")
		return
	case nt.wa.cfg.publicHTTP && !nt.wa.cfg.confirmLinkHTTP:
		refuse("the WhatsApp gateway is not private enough for a confirmation link")
		return
	case !person.usable():
		refuse("the author has no WhatsApp number in the task tracker")
		return
	case a.Nonce == "" || len(a.Nonce) > trMaxNonce:
		refuse("the task tracker issued no confirmation")
		return
	case conn.cl.devDoneOff(p.now()):
		refuse("the task tracker does not accept confirmations from GAOS")
		return
	}
	token, hash, err := newConfirmToken()
	if err != nil {
		p.logf("merge write-back: no token could be drawn: %v", err)
		return
	}
	now := p.now()
	title := mergeClean(a.Task.Title)
	task := confirmTask{Code: w.code, Product: b.ProductCode, Conn: conn.name, Nonce: a.Nonce, Title: title, URL: link}
	if _, err := p.st.SetMergeState(ctx, c.ProductID, c.Key, MergePatch{IfNote: MergePending, Note: MergeMinting, Hash: hash,
		Person: person.ID, Expires: now.Add(confirmTTL).Unix(), Task: task.json()}); err != nil {
		p.logf("merge write-back: the confirmation of %s could not be stored (%v); nothing sent", prSelfRef(c), err)
		return
	}
	for _, x := range others {
		_, _ = p.st.SetMergeState(ctx, x.ProductID, x.Key, MergePatch{IfNote: MergePending, Note: MergeGrouped})
	}
	owner, repo, _ := ghOwnerRepo(c.Repo)
	ref := mergeRef(c, others)
	bell := "PR " + ref + ", linked to task " + w.code + ", has been merged, but the task is still in development; a confirmation link was sent to the author"
	wa := "Task " + w.code + ": your pull request merged while the task is in development. Confirm it (one use, 24 hours):\n" +
		strings.TrimRight(nt.publicURL, "/") + "/m#" + token
	if title != "" || link != "" {
		line := mergeDefang(title)
		if link != "" {
			line = strings.TrimSpace(line + " (" + link + ")")
		}
		wa += "\n" + line
	}
	err = nt.NotifyPRLink(ctx, c.ProductID, owner, repo, c.Number, c.TaskID, bell, wa, person.jid(), "ext:"+sanitizeIDPart(person.Username))
	if err != nil {
		if _, serr := p.st.SetMergeState(ctx, c.ProductID, c.Key, MergePatch{IfNote: MergeMinting, Note: MergeRefused, ClearConfirm: true}); serr == nil {
			nt.RaiseMerged(ctx, c.ProductID, owner, repo, c.Number, c.TaskID,
				mergeSentence(mergeT3, ref, w.code, "", "the confirmation link could not be delivered", false))
		}
		return
	}
	_, _ = p.st.SetMergeState(ctx, c.ProductID, c.Key, MergePatch{IfNote: MergeMinting, Note: MergeConfirm})
	p.logf("merge write-back: a confirmation link for %s was sent", prSelfRef(c))
}

// newConfirmToken draws a 256-bit token and its lowercase hex SHA-256 (§5.1 step 7).
func newConfirmToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, confirmHashOf(token), nil
}

func confirmHashOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// mergeFinish moves the carrier from `from` to `to` (a CAS) and, when it leaves pending, the wait's
// other rows to grouped. It reports whether the carrier moved.
func (p *fixPRPoller) mergeFinish(ctx context.Context, w mergeWait, from, to string, extra *MergePatch) bool {
	patch := MergePatch{IfNote: from, Note: to}
	if extra != nil {
		patch = *extra
		patch.IfNote, patch.Note = from, to
	}
	if _, err := p.st.SetMergeState(ctx, w.carrier.ProductID, w.carrier.Key, patch); err != nil {
		if !errors.Is(err, errMergeConflict) {
			p.logf("merge write-back: %s could not be recorded: %v", prSelfRef(w.carrier), err)
		}
		return false
	}
	for _, x := range w.rows[1:] {
		_, _ = p.st.SetMergeState(ctx, x.ProductID, x.Key, MergePatch{IfNote: MergePending, Note: MergeGrouped})
	}
	p.mergeForget(w.key())
	p.logf("merge write-back: %s %s", prSelfRef(w.carrier), to)
	return true
}

// The notice texts (§4.4).
const (
	mergeT1 = iota
	mergeT1Already
	mergeT3
)

// mergeRef is the carrier's owner/repo#n, with up to three other pull requests of its wait.
func mergeRef(c PullRequest, others []PullRequest) string {
	ref := prSelfRef(c)
	if len(others) == 0 {
		return ref
	}
	var names []string
	for i, o := range others {
		if i == mergeMaxOthers {
			names = append(names, fmt.Sprintf("and %d more", len(others)-mergeMaxOthers))
			break
		}
		names = append(names, prSelfRef(o))
	}
	return ref + " (with " + strings.Join(names, ", ") + ")"
}

// mergeSentence is one notice text; with link false the parenthesis is left out (the bell's text).
func mergeSentence(kind int, ref, code, link, extra string, withLink bool) string {
	task := "task " + code
	if withLink && link != "" {
		task += " (" + link + ")"
	}
	head := "PR " + ref + ", linked to " + task + ", has been merged; its deployment status "
	switch kind {
	case mergeT1:
		return head + "is now MERGED"
	case mergeT1Already:
		if extra == "" {
			extra = "further along"
		}
		return head + "is already " + extra
	}
	return head + "was not changed: " + extra
}

// mergeTell sends one pr:merged notice to the carrier's author (author-only route).
func (p *fixPRPoller) mergeTell(ctx context.Context, c PullRequest, others []PullRequest, code, link string, kind int, extra string) {
	nt := p.alert.nt
	if nt == nil {
		return
	}
	owner, repo, ok := ghOwnerRepo(c.Repo)
	if !ok {
		return
	}
	extra = mergeClean(extra)
	ref := mergeRef(c, others)
	bell := mergeSentence(kind, ref, code, "", extra, false)
	wa := mergeSentence(kind, ref, code, link, mergeDefang(extra), true)
	_ = nt.NotifyMerged(ctx, c.ProductID, owner, repo, c.Number, c.Author, c.TaskID, bell, wa)
}

// mergeBell records a give-up no developer can fix in the bell only (§4.2 step 3).
func (p *fixPRPoller) mergeBell(ctx context.Context, c PullRequest, code string, others []PullRequest, extra string) {
	nt := p.alert.nt
	if nt == nil {
		return
	}
	owner, repo, ok := ghOwnerRepo(c.Repo)
	if !ok {
		return
	}
	nt.RaiseMerged(ctx, c.ProductID, owner, repo, c.Number, c.TaskID, mergeSentence(mergeT3, mergeRef(c, others), code, "", extra, false))
}

// mergeDefang makes a tracker value unable to become a link in WhatsApp (§4.4): every scheme and
// every address dot defanged, as the review alert does (alertSafeText).
func mergeDefang(s string) string {
	s = alertScheme.ReplaceAllStringFunc(s, func(m string) string {
		scheme := m[:len(m)-3]
		switch strings.ToLower(scheme) {
		case "http":
			scheme = "hxxp"
		case "https":
			scheme = "hxxps"
		}
		return scheme + "[:]//"
	})
	return defangDots(s)
}

// mergeClean is one tracker value made a line (§4.7): invisible runes out, one line, capped.
func mergeClean(s string) string { return stripBR53(afLineText(s, mergeTextRunes)) }

// mergeMem, mergeRemember and mergeForget keep a wait's nextTry and lastReason.
func (p *fixPRPoller) mergeMem(k string) mergeWaitMem {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mergeMemo[k]
}

func (p *fixPRPoller) mergeRemember(k string, next time.Time, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mergeMemo == nil {
		p.mergeMemo = map[string]mergeWaitMem{}
	}
	m := p.mergeMemo[k]
	if !next.IsZero() {
		m.next = next
	}
	m.reason = reason
	p.mergeMemo[k] = m
}

func (p *fixPRPoller) mergeForget(k string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.mergeMemo, k)
}
