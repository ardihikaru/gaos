package main

// Review now after a canceled review card (D-174).

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestReviewNowReopensACanceledCard(t *testing.T) {
	ran := func(e *reviewEnv, id string) {
		e.st.mu.Lock()
		defer e.st.mu.Unlock()
		e.st.runs = append(e.st.runs, TaskRunRecord{ID: "run-" + id, TaskID: id, DeskID: "p-1", Attempt: 1, Status: RunStatusExited, StartedAt: 1000, EndedAt: 1060})
	}
	landed := func(found bool, err error) func(context.Context, string, string, int, string) (bool, error) {
		return func(context.Context, string, string, int, string) (bool, error) { return found, err }
	}
	for name, c := range map[string]struct {
		set    func(e *reviewEnv, id string)
		code   int
		want   string
		status string // "" is started
	}{
		"it never ran":        {func(*reviewEnv, string) {}, 200, "started", ""},
		"it ran, not posted":  {func(e *reviewEnv, id string) { ran(e, id); e.srv.flow.landed = landed(false, nil) }, 200, "started", ""},
		"its post had landed": {func(e *reviewEnv, id string) { ran(e, id); e.srv.flow.landed = landed(true, nil) }, 200, "was already posted", StatusCanceled},
		"the forge is silent": {func(e *reviewEnv, id string) { ran(e, id); e.srv.flow.landed = landed(false, errors.New("down")) }, 424, "try again in a minute", StatusCanceled},
		"it is posting":       {func(e *reviewEnv, id string) { e.srv.flow.posting = func(c string) bool { return c == id } }, 409, "still finishing this review", StatusCanceled},
		"its conversation is archived": {func(e *reviewEnv, id string) {
			ran(e, id)
			e.srv.flow.landed = landed(false, nil)
			if _, err := e.st.ArchiveConversation(context.Background(), "p-1", id, testEmail, true); err != nil {
				t.Fatal(err)
			}
		}, 200, "is archived; restore it", StatusCanceled},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newReviewEnv(t)
			id := e.plan(t, prJobReviewer, StatusCanceled, "")
			c.set(e, id)
			code, body, _ := e.post(t, "prs")
			if code != c.code || !strings.Contains(plainText(body), c.want) {
				t.Errorf("answered %d %.300q; want %d with %q", code, plainText(body), c.code, c.want)
			}
			got := e.card(id).Status
			if c.status == "" && got != StatusDispatched && got != StatusRunning || c.status != "" && got != c.status {
				t.Errorf("the card is %s, want %q (empty: started)", got, c.status)
			}
		})
	}
	// A review that is being read claims its card.
	p := &prReviewer{}
	if p.posting("c") || !p.claim("c") || !p.posting("c") {
		t.Error("the claim of a card is not what posting reports")
	}
	if p.release("c"); p.posting("c") {
		t.Error("a released card still counts as posting")
	}
}

func TestOnlyReviewNowLeavesCanceled(t *testing.T) {
	ctx := context.Background()
	e, _ := newReviewEnv(t)
	id := e.plan(t, prJobReviewer, StatusCanceled, "")
	still := func(what string) {
		t.Helper()
		if got := e.card(id).Status; got != StatusCanceled {
			t.Fatalf("%s moved the canceled card to %s", what, got)
		}
	}
	for _, rule := range []string{MoveApprove, MoveRedo, MoveRetry, MoveUnblock, MoveSchedule, MoveSendBack, RuleRequeued, MoveNotStarted} {
		e.st.mu.Lock()
		e.st.moveTaskLocked(id, StatusReady, rule)
		e.st.mu.Unlock()
		still("the rule " + rule)
	}
	for _, col := range []string{ColBacklog, ColReady, ColWorking, ColReview, ColDone} {
		_, _ = e.st.MoveCard(ctx, "p-1", id, CardMove{Column: col, Actor: testEmail, Admin: true})
		still("a drop on " + col)
	}
	e.srv.flow.handle(ctx, e.event())
	still("a second delivery")
	if err := e.srv.startOwnReview(ctx, "p-1", queueRepo, 42, "op"); err == nil || err.Error() != reviewCanceled {
		t.Errorf("the merge sheet's start answered %v, want %q", err, reviewCanceled)
	}
	still("the merge sheet")
	for _, role := range []string{"backend", "unit-test", ""} {
		tr := TaskRecord{ID: "t-x", Role: role, DedupKey: queueRepo + "#1:x", Status: StatusCanceled}
		if moveTask(&tr, StatusReady) == nil {
			t.Errorf("a canceled %q card can be reopened; only a review may", role)
		}
	}
	tr := TaskRecord{ID: "t-y", Role: roleReviewerBE, Status: StatusCanceled}
	if moveTask(&tr, StatusReady) == nil {
		t.Error("a canceled reviewer card without a pull request can be reopened")
	}
}
