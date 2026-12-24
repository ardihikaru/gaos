package main

import (
	"context"
	"sort"
	"strconv"
)

// The notification bell (D-128, docs/designs/notification-bell.md).
//
// Every line the notifier is asked to deliver is first recorded as one
// NoticeRaised event -- cleaned, screened, one line -- whether or not WhatsApp
// is on. The back office shows them on /notifications and counts the unseen
// ones on a bell; the live channel names the hint "notice".
//
// This file holds the store half; bell_notify.go the notifier half and
// bell_view.go the routes, the read mark and the page.

// NoticeIn is one notice as the notifier hands it to the store. Kind is the
// notice kind (unit:failure, review:high, ...), never Event.Kind; Text is the
// final stored text (§3.3); Ref is "<entry>#<n>", "#<n>" or ""; Card a task id.
type NoticeIn struct {
	Kind, Text, Ref, Card string
}

// Notice is one NoticeRaised as the page reads it.
type Notice struct {
	Seq       int
	At        int64
	ProductID string
	Kind      string
	Text      string
	Ref       string
	Card      string
}

// RaiseNotice records one NoticeRaised. The payload is built fresh, never from
// deskPayload: a notice with no card must not borrow the desk's current task.
func (s *MemStore) RaiseNotice(ctx context.Context, productID string, n NoticeIn) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deskIdxByID(productID) < 0 {
		return Result{}, ErrNotFound
	}
	return Result{NewEvents: []Event{s.raiseLocked(productID, n)}}, nil
}

// raiseLocked emits one NoticeRaised. Caller holds s.mu.
func (s *MemStore) raiseLocked(productID string, n NoticeIn) Event {
	return s.emit(NoticeRaised, productID, n.Text, KindInfo, EventPayload{Rule: n.Kind, Task: n.Card, Reason: n.Ref})
}

// noticeIdxLocked is the positions of every NoticeRaised, in seq order, read
// through the store's lazy index (timing.go). Caller holds s.mu.
func (s *MemStore) noticeIdxLocked() []int {
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	s.extendIndexLocked()
	return s.noticeIdx
}

// noticeTopLocked is the highest notice seq the stream knows of: a clear keeps the number
// when its notices are gone. Caller holds s.mu.
func (s *MemStore) noticeTopLocked() int {
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	s.extendIndexLocked()
	return s.noticeTop
}

func noticeOf(e Event) Notice {
	return Notice{Seq: e.Seq, At: e.At, ProductID: e.DeskID, Kind: e.Payload.Rule, Text: e.Text, Ref: e.Payload.Reason, Card: e.Payload.Task}
}

// Notices is the newest notices first, at most limit, without the cleared ones (D-173).
func (s *MemStore) Notices(ctx context.Context, limit int) ([]Notice, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := s.noticeLiveLocked()
	if limit <= 0 || limit > len(idx) {
		limit = len(idx)
	}
	out := make([]Notice, 0, limit)
	for k := len(idx) - 1; k >= 0 && len(out) < limit; k-- {
		out = append(out, noticeOf(s.events[idx[k]]))
	}
	return out, nil
}

// NoticesAfter is how many notices have a seq greater than seq, the highest
// notice seq there ever was (0: none), deleted or not, so that no read mark goes stale, and the stream's epoch: the first event's At and Seq.
// A memory store writes a new genesis at every boot, so its epoch moves with
// each restart and an old read mark counts as no mark (§3.8).
func (s *MemStore) NoticesAfter(ctx context.Context, seq int) (int, int, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	live, top := s.noticeLiveLocked(), s.noticeTopLocked()
	epoch := "0"
	if len(s.events) > 0 {
		epoch = strconv.FormatInt(s.events[0].At, 10) + "-" + strconv.Itoa(s.events[0].Seq)
	}
	k := sort.Search(len(live), func(k int) bool { return s.events[live[k]].Seq > seq })
	return len(live) - k, top, epoch, nil
}
