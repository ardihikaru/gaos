package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Cleaning up the Notifications page (D-173, docs/designs/notifications-cleanup.md).
//
// One NoticesCleared event says which notices the page and the bell no longer show, and
// stays. The notices it names are then deleted, from memory and from the database: the one
// exception to the append-only stream (BR-04, D-175, docs/designs/notifications-hard-delete.md).

const (
	noticeClearDays    = 10 // what the dialog opens with
	noticeClearDaysMax = 3650
	// noticeSubject stands where a product id would: a clear belongs to no product.
	noticeSubject = "notifications"
)

var (
	errNoticesChanged = errors.New("The list changed. Check the new number.")
	noticeClearFirst  = "2000-01-01" // no valid date is then the 0 that means "no bound"
)

// NoticeClear is which notices a clear takes: From <= At < Until, 0 for no
// bound, and never one raised after Upto. Count is how many the person saw.
type NoticeClear struct {
	From, Until int64
	Upto        int
	Count       int
}

func (c NoticeClear) matches(e Event) bool {
	return e.Seq <= c.Upto && (c.From == 0 || e.At >= c.From) && (c.Until == 0 || e.At < c.Until)
}

// NoticeCleared is the newest clear, as the page names it.
type NoticeCleared struct {
	At    int64
	By    string // an alias, never an address
	Count int
}

// noticeLiveLocked is the positions of the notices no clear has taken, in seq
// order. Caller holds s.mu.
func (s *MemStore) noticeLiveLocked() []int {
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	s.extendIndexLocked()
	return s.noticeLive
}

// clearNoticesLocked takes a clear's notices out of the live index. It builds a
// new slice: a reader may still hold the old one. Caller holds s.timingMu.
func (s *MemStore) clearNoticesLocked(c NoticeClear) {
	keep := make([]int, 0, len(s.noticeLive))
	for _, i := range s.noticeLive {
		if !c.matches(s.events[i]) {
			keep = append(keep, i)
		}
	}
	s.noticeLive = keep
}

func (s *MemStore) countNoticesLocked(c NoticeClear) (match, total int) {
	for _, i := range s.noticeLiveLocked() {
		e := s.events[i]
		if e.Seq <= c.Upto {
			total++
		}
		if c.matches(e) {
			match++
		}
	}
	return match, total
}

// CountNotices is how many listed notices a clear would take, of how many up to c.Upto.
func (s *MemStore) CountNotices(ctx context.Context, c NoticeClear) (match, total int, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	match, total = s.countNoticesLocked(c)
	return match, total, nil
}

// LastNoticeClear is the newest clear on the stream.
func (s *MemStore) LastNoticeClear(ctx context.Context) (NoticeCleared, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	s.extendIndexLocked()
	if s.noticeClear < 0 {
		return NoticeCleared{}, false, nil
	}
	e := s.events[s.noticeClear]
	return NoticeCleared{At: e.At, By: e.Payload.Actor, Count: e.Payload.Cleared.Count}, true, nil
}

// SeqRange names deleted notices by their seqs, both ends included.
type SeqRange struct{ From, To int }

// noticeIsRecord says whether a cleared notice stays stored, off the page. Some changes
// have no other event (BR-02): who set the AI switch, an AI profile or a policy proposal.
// And a snapshot may hold the log lines an old notice carried, so a replay needs it (BR-21).
func noticeIsRecord(e Event) bool {
	switch e.Payload.Rule {
	case noticeAISwitch, noticeAIProfile, kindPolicyProposal:
		return true
	}
	return len(e.Payload.Logs) > 0
}

// purgeNoticesLocked takes every cleared notice that is no record out of the stream and
// answers their seqs and number. No range spans a notice that stays. The stream becomes a
// new slice and the indexes, which hold positions, are built again. Caller holds s.mu.
func (s *MemStore) purgeNoticesLocked() (gone []SeqRange, n int) {
	idx, live := s.noticeIdxLocked(), s.noticeLiveLocked()
	drop := map[int]bool{}
	open := false
	for _, i := range idx {
		if len(live) > 0 && live[0] == i {
			live, open = live[1:], false
			continue
		}
		e := s.events[i]
		if noticeIsRecord(e) {
			open = false
			continue
		}
		drop[i] = true
		if !open {
			gone, open = append(gone, SeqRange{From: e.Seq}), true
		}
		gone[len(gone)-1].To = e.Seq
	}
	if len(drop) == 0 {
		return nil, 0
	}
	keep := make([]Event, 0, len(s.events)-len(drop))
	for i, e := range s.events {
		if !drop[i] {
			keep = append(keep, e)
		}
	}
	s.events = keep
	s.timingMu.Lock()
	s.timingIdx = nil
	s.timingMu.Unlock()
	return gone, len(drop)
}

// ClearNotices deletes the notices c names, for every account. When c.Count is
// not what matches now, nothing is written: the person confirmed another number.
func (s *MemStore) ClearNotices(ctx context.Context, c NoticeClear, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.Upto = min(c.Upto, s.noticeTopLocked())
	if match, _ := s.countNoticesLocked(c); match == 0 || match != c.Count {
		return Result{}, errNoticesChanged
	}
	ev := s.emit(NoticesCleared, noticeSubject, "Notifications cleared: "+strconv.Itoa(c.Count), KindInfo,
		EventPayload{Actor: actorAlias(actor), Cleared: &c})
	gone, _ := s.purgeNoticesLocked()
	return Result{NewEvents: []Event{ev}, NoticeDeletes: gone, Toast: "Deleted " + noticesWord(c.Count) + "."}, nil
}

func (s *ArcadeStore) CountNotices(ctx context.Context, c NoticeClear) (int, int, error) {
	return s.proj.CountNotices(ctx, c)
}
func (s *ArcadeStore) LastNoticeClear(ctx context.Context) (NoticeCleared, bool, error) {
	return s.proj.LastNoticeClear(ctx)
}

// ClearNotices says "deleted" only when the database has done it.
func (s *ArcadeStore) ClearNotices(ctx context.Context, c NoticeClear, actor string) (Result, error) {
	return s.mutateDurable(ctx, func() (Result, error) { return s.proj.ClearNotices(ctx, c, actor) })
}

// purgeCleared deletes at boot what a clear named and the database still holds: every clear
// before v0.132.0 only hid. When the database refuses, the page is right all the same and
// the next boot tries again.
func (s *ArcadeStore) purgeCleared(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.proj.mu.Lock()
	gone, n := s.proj.purgeNoticesLocked()
	s.proj.mu.Unlock()
	if n == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, backgroundPersistBudget)
	defer cancel()
	if err := s.writeResult(ctx, Result{NoticeDeletes: gone}); err != nil {
		log.Printf("%d cleared notification(s) are still in the database, the next start tries again: %v", n, err)
		return
	}
	log.Printf("deleted %d cleared notification(s), events %d to %d", n, gone[0].From, gone[len(gone)-1].To)
}

func (s *ArcadeStore) deleteNotices(ctx context.Context, tx *ArcadeTx, r SeqRange) error {
	return tx.Command(ctx, `DELETE FROM Event WHERE tenantId = :t AND type = 'NoticeRaised' AND seq >= :a AND seq <= :b`,
		map[string]any{"t": s.tenant, "a": r.From, "b": r.To}, nil)
}

func (readOnly) ClearNotices(context.Context, NoticeClear, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func noticesWord(n int) string {
	if n == 1 {
		return "1 notification"
	}
	return thousands(n) + " notifications"
}

// ---------- the dialog ----------

// NoticesClearView is the open "Clean up notifications" dialog.
type NoticesClearView struct {
	Upto              int
	Days, DaysMax     int
	Date, First, Last string // YYYY-MM-DD, in the page's zone
	Line              NoticesClearLine
}

// NoticesClearLine is what the form's values would do. app.js labels the action from it.
type NoticesClearLine struct {
	N     int // 0: nothing to delete, the action is off
	Text  string
	Label string
	Bad   bool // the values cannot be read; Text says why
	OOB   bool // an answer to the form: it replaces the line on the page
}

// clearDay is a date field's value, a day in the page's zone.
func clearDay(t time.Time) string { return t.In(pageZone).Format(time.DateOnly) }

// parseNoticeClear is the only reader of the form's range.
func parseNoticeClear(get func(string) string, now time.Time) (NoticeClear, error) {
	upto, err := strconv.Atoi(get("upto"))
	if err != nil || upto <= 0 {
		return NoticeClear{}, reject("The form is incomplete. Close it and open it again.")
	}
	c := NoticeClear{Upto: upto}
	switch get("mode") {
	case "all":
	case "older":
		n, err := strconv.Atoi(strings.TrimSpace(get("days")))
		if err != nil || n < 1 || n > noticeClearDaysMax {
			return NoticeClear{}, reject("Enter a number of days from 1 to " + strconv.Itoa(noticeClearDaysMax) + ".")
		}
		c.Until = now.Add(-time.Duration(n) * 24 * time.Hour).Unix()
	case "date":
		v := get("date")
		d, err := time.ParseInLocation(time.DateOnly, v, pageZone)
		if err != nil || v < noticeClearFirst || v > clearDay(now) {
			return NoticeClear{}, reject("Choose a date from " + noticeClearFirst + " to today.")
		}
		switch get("side") {
		case "before":
			c.Until = d.Unix()
		case "since":
			c.From = d.Unix()
		default:
			return NoticeClear{}, reject("Choose Before or Since.")
		}
	default:
		return NoticeClear{}, reject("Choose which notifications to delete.")
	}
	return c, nil
}

func (s *server) noticesClearLine(ctx context.Context, get func(string) string) NoticesClearLine {
	c, err := parseNoticeClear(get, time.Now())
	if err != nil {
		return NoticesClearLine{Text: err.Error(), Label: "Delete notifications", Bad: true}
	}
	n, total, err := s.store.CountNotices(ctx, c)
	switch {
	case err != nil:
		return NoticesClearLine{Text: "The count could not be read. Change a value to try again.", Label: "Delete notifications", Bad: true}
	case n == 0:
		return NoticesClearLine{Text: "No notification matches.", Label: "Delete notifications"}
	}
	text := thousands(n) + " of " + noticesWord(total) + " will be deleted. "
	switch total - n {
	case 0:
		text += "None stay."
	case 1:
		text += "1 stays."
	default:
		text += thousands(total-n) + " stay."
	}
	return NoticesClearLine{N: n, Text: text, Label: "Delete " + noticesWord(n)}
}

// handleNoticesClearSheet is GET /ui/notices/clear: the dialog, with the default choice counted.
func (s *server) handleNoticesClearSheet(w http.ResponseWriter, r *http.Request) {
	if !s.requireBO(w, r) {
		return
	}
	_, highest, _, err := s.store.NoticesAfter(r.Context(), 0)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := time.Now()
	cv := &NoticesClearView{Upto: highest, Days: noticeClearDays, DaysMax: noticeClearDaysMax,
		Date: clearDay(now.AddDate(0, 0, -noticeClearDays)), First: noticeClearFirst, Last: clearDay(now)}
	cv.Line = s.noticesClearLine(r.Context(), func(k string) string {
		return map[string]string{"mode": "older", "days": strconv.Itoa(cv.Days), "upto": strconv.Itoa(highest)}[k]
	})
	v, _ := s.newView(r)
	v.NoticesClear = cv
	w.Header().Set("Cache-Control", "no-store")
	s.rend.Render(w, http.StatusOK, "notices-clear-modal", v)
}

// handleNoticesClearCount is GET /ui/notices/clear/count: the line for the form's values.
func (s *server) handleNoticesClearCount(w http.ResponseWriter, r *http.Request) {
	if !s.requireBO(w, r) {
		return
	}
	v, _ := s.newView(r)
	v.NoticesClear = &NoticesClearView{Line: s.noticesClearLine(r.Context(), r.URL.Query().Get)}
	v.NoticesClear.Line.OOB = true
	w.Header().Set("Cache-Control", "no-store")
	s.rend.Render(w, http.StatusOK, "notices-clear-line-oob", v)
}

// handleNoticesClear is POST /ui/notices/clear. The gate has refused a read-only account.
func (s *server) handleNoticesClear(w http.ResponseWriter, r *http.Request) {
	if !s.requireBO(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		s.failStatus(w, r, reject("The form could not be read."), http.StatusBadRequest)
		return
	}
	c, err := parseNoticeClear(r.PostForm.Get, time.Now())
	if err == nil {
		if c.Count, _ = strconv.Atoi(r.PostForm.Get("expect")); c.Count <= 0 {
			err = reject("There is nothing to delete.")
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.mut(r).ClearNotices(r.Context(), c, actorOf(r))
	if errors.Is(err, errNoticesChanged) {
		v, _ := s.newView(r)
		v.Toast = err.Error()
		v.NoticesClear = &NoticesClearView{Line: s.noticesClearLine(r.Context(), r.PostForm.Get)}
		v.NoticesClear.Line.OOB = true
		w.WriteHeader(http.StatusConflict)
		s.rend.RenderWithChrome(w, "notices-clear-line-oob", v)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := s.applyResult(r, res)
	s.sheet(w, r, v, "notifications", "", "")
	s.rend.RenderWithChrome(w, "bo-main-oob", v)
}
