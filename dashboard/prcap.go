package main

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// The pull-request card cap, visible and nothing dropped (D-120, docs/designs/pr-card-cap.md).
//
// GAOS_PR_MAX_OPEN bounds a product's open pull-request cards. An opened pull request the cap
// refuses keeps its row, marked CapSkippedAt, and replanCapped plans it -- oldest first, one a
// product a tick -- as soon as cards finish. A merge frees the cap of the blocked e2e card that no
// person can act on any more.

// markCapSkippedLocked marks the row of an opened pull request the cap refused, keeping the first
// time. It answers the row when it changed. s.mu is held.
func (s *MemStore) markCapSkippedLocked(m *Master, ev PREvent) []PullRequest {
	if ev.Type != prTypeOpened || ev.PRNumber <= 0 {
		return nil
	}
	key := pullRequestKey(m.ID, ev.Org+"/"+ev.Repo, ev.PRNumber)
	row, ok := s.pullRequests[key]
	if !ok {
		return nil
	}
	changed := false
	if row.State == PRStateClosed { // a reopened pull request (§2.2)
		row.State, row.FinalAt, changed = PRStateOpen, 0, true
	}
	if row.CapSkippedAt == 0 {
		row.CapSkippedAt, changed = autoFixNow(), true
	}
	if !changed {
		return nil
	}
	s.pullRequests[key] = row
	return []PullRequest{row}
}

// waitingAheadLocked reports whether another pull request of the product waits for room ahead of
// this opened one: a new pull request never overtakes the queue (§2.2). s.mu is held.
func (s *MemStore) waitingAheadLocked(productID string, ev PREvent) bool {
	self := pullRequestKey(productID, ev.Org+"/"+ev.Repo, ev.PRNumber)
	mine := int64(0)
	if r, ok := s.pullRequests[self]; ok {
		mine = r.CapSkippedAt
	}
	for k, r := range s.pullRequests {
		if k == self || r.ProductID != productID || r.CapSkippedAt == 0 || r.Kind != PRKindReview || r.State != PRStateOpen {
			continue
		}
		if mine == 0 || r.CapSkippedAt < mine || (r.CapSkippedAt == mine && k < self) {
			return true
		}
	}
	return false
}

// clearCapSkippedLocked clears a row's mark and answers the row when it changed. s.mu is held.
func (s *MemStore) clearCapSkippedLocked(productID, repo string, n int) []PullRequest {
	key := pullRequestKey(productID, repo, n)
	row, ok := s.pullRequests[key]
	if !ok || row.CapSkippedAt == 0 {
		return nil
	}
	row.CapSkippedAt = 0
	s.pullRequests[key] = row
	return []PullRequest{row}
}

// ClearCapSkipped clears the mark without planning: the pull request closed, merged, became a
// draft, or is a fork or a stranger's.
func (s *MemStore) ClearCapSkipped(ctx context.Context, productID, repo string, n int) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.clearCapSkippedLocked(productID, repo, n)
	if len(rows) == 0 {
		return Result{}, nil
	}
	return Result{PullRequests: rows}, nil
}

func (s *ArcadeStore) ClearCapSkipped(ctx context.Context, productID, repo string, n int) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.ClearCapSkipped(ctx, productID, repo, n) })
}

func (readOnly) ClearCapSkipped(context.Context, string, string, int) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// OpenPRCards is the count the cap is checked against.
func (s *MemStore) OpenPRCards(ctx context.Context, productID string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.masterPtr(productID) == nil {
		return 0, ErrNotFound
	}
	return s.openPRCardsLocked(productID), nil
}

func (s *ArcadeStore) OpenPRCards(ctx context.Context, productID string) (int, error) {
	return s.proj.OpenPRCards(ctx, productID)
}

// capWaiting are a product's open review rows the cap refused, oldest first.
func capWaiting(rows []PullRequest) []PullRequest {
	var out []PullRequest
	for _, r := range rows {
		if r.CapSkippedAt > 0 && r.Kind == PRKindReview && r.State == PRStateOpen {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CapSkippedAt != out[j].CapSkippedAt {
			return out[i].CapSkippedAt < out[j].CapSkippedAt
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// replanCapped plans, for each product with room, its oldest pull request waiting for it (§2.2).
// It runs on the auto-fix ticker, outside every lock, and makes no GitHub call while a product's
// cap is full. It answers how many pull requests it handed to the flow.
func (f *prFlow) replanCapped(ctx context.Context) int {
	// D-133: a pull request waiting for card room keeps waiting while the switch is off (BR-74).
	if f == nil || f.gh == nil || !f.st.AIFlag().Load() {
		return 0
	}
	fl, err := f.st.Snapshot(ctx)
	if err != nil || fl.Stats.Replay {
		return 0
	}
	n := 0
	for _, d := range fl.Desks {
		rows, err := f.st.PullRequests(ctx, d.ID)
		if err != nil {
			continue
		}
		waiting := capWaiting(rows)
		if len(waiting) == 0 {
			continue
		}
		open, err := f.st.OpenPRCards(ctx, d.ID)
		if err != nil || open >= prMaxOpen() {
			continue
		}
		w := waiting[0]
		owner, repo, ok := ghOwnerRepo(w.Repo)
		if !ok {
			continue
		}
		pr, skip, err := f.prepare(ctx, owner, repo, w.Number)
		if err != nil {
			if lookupTransient(err) {
				continue // the next tick tries again
			}
			skip = "lookup-" + ghErrorClass(err)
		}
		if skip == "" && (pr.Merged || !strings.EqualFold(pr.State, "open")) {
			skip = "closed"
		}
		if skip != "" {
			f.logf("prflow: cap: %s#%d no longer waits (%s)", w.Repo, w.Number, skip)
			if _, err := f.st.ClearCapSkipped(ctx, d.ID, w.Repo, w.Number); err != nil && !errors.Is(err, ErrNotFound) {
				f.logf("prflow: cap: the mark could not be cleared: %v", err)
			}
			n++
			continue
		}
		f.logf("prflow: cap: room on %s; planning %s#%d", d.ID, w.Repo, w.Number)
		f.handle(ctx, PREvent{Kind: "github", Type: prTypeOpened, Org: owner, Repo: repo, PRNumber: w.Number, Title: pr.Title})
		n++
	}
	return n
}

// e2eStillWaits reports whether a blocked e2e card of a merged pull request still waits on a
// person (§2.3): a catalog pull request in review, a planned case to move to Ready, or a planner
// card in flight.
func (s *MemStore) e2eStillWaitsLocked(t *TaskRecord) bool {
	if strings.HasPrefix(t.BlockReason, "catalog pull request ") || strings.HasPrefix(t.BlockReason, plannedReasonPrefix) {
		return true
	}
	owner, repo, n, ok := prKeyParts(t.DedupKey)
	if !ok {
		return false
	}
	ref := strings.ToLower(owner + "/" + repo + "#" + itoa(n))
	for i := range s.tasks {
		o := &s.tasks[i]
		if o.DeskID != t.DeskID || o.Role != jobAutomationPlanner ||
			o.Status == StatusDone || o.Status == StatusCanceled || o.Status == StatusFailed {
			continue
		}
		if strings.HasSuffix(strings.ToLower(o.DedupKey), ref) {
			return true
		}
	}
	return false
}

// cancelMergedE2ELocked cancels t, a blocked e2e-automation card of a merged pull request that no
// person waits on. It answers the move, or nil. s.mu is held.
func (s *MemStore) cancelMergedE2ELocked(t *TaskRecord) []Event {
	if t == nil || t.Status != StatusBlocked || !strings.HasSuffix(t.DedupKey, ":"+prJobE2EBuild) || s.e2eStillWaitsLocked(t) {
		return nil
	}
	if mv, ok := s.moveTaskLocked(t.ID, StatusCanceled, RulePRMerged); ok {
		return []Event{mv}
	}
	return nil
}

// CancelMergedBlockedE2E is the poller's sweep (§2.3): every blocked e2e card whose pull request
// row is merged and that no person waits on is canceled.
func (s *MemStore) CancelMergedBlockedE2E(ctx context.Context) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var evs []Event
	for i := range s.tasks {
		t := &s.tasks[i]
		if t.Status != StatusBlocked || !strings.HasSuffix(t.DedupKey, ":"+prJobE2EBuild) {
			continue
		}
		owner, repo, n, ok := prKeyParts(t.DedupKey)
		if !ok {
			continue
		}
		row, ok := s.pullRequests[pullRequestKey(t.DeskID, owner+"/"+repo, n)]
		if !ok || row.State != PRStateMerged {
			continue
		}
		evs = append(evs, s.cancelMergedE2ELocked(t)...)
	}
	if len(evs) == 0 {
		return Result{}, nil
	}
	return Result{NewEvents: evs, Floor: s.floor()}, nil
}

func (s *ArcadeStore) CancelMergedBlockedE2E(ctx context.Context) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.CancelMergedBlockedE2E(ctx) })
}

func (readOnly) CancelMergedBlockedE2E(context.Context) (Result, error) { return Result{}, nil }

// withRows adds rows to a Result's list, a later copy of a key replacing the earlier one.
func withRows(rows []PullRequest, add ...PullRequest) []PullRequest {
	for _, a := range add {
		replaced := false
		for i := range rows {
			if rows[i].Key == a.Key {
				rows[i], replaced = a, true
			}
		}
		if !replaced {
			rows = append(rows, a)
		}
	}
	return rows
}
