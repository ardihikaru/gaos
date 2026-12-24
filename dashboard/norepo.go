package main

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
)

// No card without a repository (D-167, docs/designs/automation-kind-and-repo-cards.md §3.2): the
// desk every product needs for its cards, and the one sweep of the cards that were planned without
// a repository.

// RuleNoRepository names the actor of the moves that cancel a card with no repository.
const RuleNoRepository = "no-repository"

// seatDeskLocked answers the index of a product's desk, seating an idle one when it has none, and
// gives a desk with no workflow the next wf-<n> id: a pull request and a repository task both plan
// their cards on it. -1 for an unknown product. No event records it, and the fold skips the events
// of a desk it never seated (fold.go), so a parked floor does not show one. Caller holds s.mu.
func (s *MemStore) seatDeskLocked(productID string) int {
	idx := s.deskIdxByID(productID)
	if idx < 0 {
		var p *Product
		for i := range s.products {
			if s.products[i].ID == productID {
				p = &s.products[i]
			}
		}
		if p == nil {
			return -1
		}
		// In (id length, id) order, the order ArcadeStore.load restores, so a
		// restart does not shift the index of any desk (the desk routes are
		// keyed by it).
		nd := Desk{ID: p.ID, Name: p.Name, Repo: p.Repo, Goal: p.Goal, State: StateIdle}
		idx = len(s.desks)
		for i, d := range s.desks {
			if len(d.ID) > len(nd.ID) || (len(d.ID) == len(nd.ID) && d.ID > nd.ID) {
				idx = i
				break
			}
		}
		if idx < len(s.desks) { // both name a desk by its index
			if s.focusIdx >= idx {
				s.focusIdx++
			}
			if s.meetingIdx >= idx {
				s.meetingIdx++
			}
		}
		s.desks = append(s.desks, Desk{})
		copy(s.desks[idx+1:], s.desks[idx:])
		s.desks[idx] = nd
	}
	if s.desks[idx].WorkflowID == "" {
		s.workflowSeq++
		s.desks[idx].WorkflowID = fmt.Sprintf("wf-%d", s.workflowSeq)
	}
	return idx
}

// SeatDesks gives every product that has no desk an idle one: the products created before
// CreateProduct seated it. The Result is empty when every product had one.
func (s *MemStore) SeatDesks(ctx context.Context) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seated := false
	for _, p := range s.products {
		if i := s.deskIdxByID(p.ID); i < 0 || s.desks[i].WorkflowID == "" {
			seated = true
			s.seatDeskLocked(p.ID)
		}
	}
	if !seated {
		return Result{}, nil
	}
	return Result{Floor: s.floor()}, nil
}

// CancelCardsWithoutRepo cancels the cards planned without a repository: no dedup key, never run,
// and only waiting. Any other BLOCKED card waits for a person and stays. A workflow with such
// a card in work is left whole; the answer names it and the card in work, with nothing written. No setting changes any of it, and
// nothing makes such a card any more, so a second call finds none. It does nothing while the floor
// is parked.
func (s *MemStore) CancelCardsWithoutRepo(ctx context.Context) (left []string, res Result, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.replayAtSeq != liveMode {
		return nil, Result{}, nil
	}
	ran := map[string]bool{}
	for _, r := range s.runs {
		ran[r.TaskID] = true
	}
	// The work of a card with a dedup key, such as a pull request's, does not count: a busy board
	// always has one, and no old card waits for it.
	active := map[string][]string{}
	for _, t := range s.tasks {
		if t.DedupKey != "" {
			continue
		}
		switch t.Status {
		case StatusDispatched, StatusRunning, StatusAwaitingInput, StatusReview:
			active[t.WorkflowID] = append(active[t.WorkflowID], t.ID+" "+t.Status)
		}
	}
	var ids []string
	skipped := map[string]bool{}
	for i := range s.tasks {
		t := &s.tasks[i]
		if t.DedupKey != "" || ran[t.ID] || t.Retry > 0 || t.Esc > 0 || !waitsOnly(t) {
			continue
		}
		if held := active[t.WorkflowID]; len(held) > 0 {
			if !skipped[t.WorkflowID] {
				skipped[t.WorkflowID] = true
				left = append(left, t.WorkflowID+" ("+strings.Join(held, ", ")+")")
			}
			continue
		}
		ids = append(ids, t.ID)
	}
	sort.Strings(left)
	var evs []Event
	for _, id := range ids {
		if e, ok := s.moveTaskLocked(id, StatusCanceled, RuleNoRepository); ok {
			evs = append(evs, e)
		}
	}
	if len(evs) == 0 {
		return left, Result{}, nil
	}
	return left, Result{Floor: s.floor(), NewEvents: evs}, nil
}

// waitsOnly is a card that waits for the scheduler or for a plan, not for a person.
func waitsOnly(t *TaskRecord) bool {
	switch t.Status {
	case StatusPending, StatusReady, StatusDeferred:
		return true
	case StatusBlocked:
		return t.BlockReason == ReasonDesignUnreviewed || t.BlockReason == ReasonQaEpicAdded
	}
	return false
}

func (s *ArcadeStore) SeatDesks(ctx context.Context) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.SeatDesks(ctx) })
}

func (s *ArcadeStore) CancelCardsWithoutRepo(ctx context.Context) (left []string, res Result, err error) {
	res, err = s.mutate(ctx, func() (Result, error) {
		var r Result
		var e error
		left, r, e = s.proj.CancelCardsWithoutRepo(ctx)
		return r, e
	})
	return left, res, err
}

// Both are the start's, not an operator's: a parked floor has nothing to seat or to sweep.
func (readOnly) SeatDesks(context.Context) (Result, error) { return Result{}, nil }
func (readOnly) CancelCardsWithoutRepo(context.Context) ([]string, Result, error) {
	return nil, Result{}, nil
}

// seatAndSweep is the start's half of D-167: it runs after the load and before the reconcile. A
// start never stops for it: what the database refused is tried again at the next one.
func seatAndSweep(ctx context.Context, st Store) {
	if _, err := st.SeatDesks(ctx); err != nil {
		log.Printf("desks: a product without one was not given a desk: %v", err)
	}
	left, res, err := st.CancelCardsWithoutRepo(ctx)
	if err != nil {
		log.Printf("cards without a repository: not canceled: %v", err)
	}
	if len(res.NewEvents) > 0 {
		var ids []string
		for _, e := range res.NewEvents {
			ids = append(ids, e.Payload.Task)
		}
		log.Printf("cards without a repository: %d canceled (%s)", len(ids), strings.Join(ids, ", "))
	}
	if len(left) > 0 {
		log.Printf("cards without a repository: left whole, a card is in work: %s", strings.Join(left, ", "))
	}
}
