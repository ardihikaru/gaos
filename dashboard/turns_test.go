package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// M14.5: sessions per task, recovery by request id, the transcript. Against
// the fake ai-manager in aimanager_test.go; no folder on this host, which is
// what a gateway turn no longer needs.

func turnStore(t *testing.T) (*MemStore, *fakeAIM, *AIMAdapter, string) {
	t.Helper()
	s := NewMemStore(1)
	f, ad := newFakeAIM(t)
	s.SetAdapter(ad)
	return s, f, ad, s.desks[0].ID
}

func turnCleared(t *testing.T, s *MemStore, desk, task string, attempt int) Cleared {
	t.Helper()
	return clearedFor(t, s, desk, task, attempt)
}

func storeEvents(s *MemStore, typ EventType) []Event {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Event
	for _, e := range s.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestARetryResumesTheTasksSessionAndAnEscalationOpensANewOne(t *testing.T) {
	s, f, ad, desk := turnStore(t)
	ctx := context.Background()
	for a := 1; a <= 2; a++ {
		f.reply = chatReply(handoffBlock("t-1", runIDFor("t-1", a)), "0.1", "")
		if _, err := s.superviseRun(ctx, ad, desk, turnCleared(t, s, desk, "t-1", a), a); err != nil {
			t.Fatalf("attempt %d: %v", a, err)
		}
	}
	if first, retry := f.bodies[0], f.bodies[1]; !first.NewSession || retry.NewSession || retry.SessionID == "" {
		t.Fatalf("attempt 1 sent %+v and the retry %+v; a retry on the same model must resume the task's session (D-056)", first, retry)
	}
	ad.Model = "claude-opus-5" // an escalation
	f.reply = chatReply(handoffBlock("t-1", runIDFor("t-1", 3)), "0.1", "")
	if _, err := s.superviseRun(ctx, ad, desk, turnCleared(t, s, desk, "t-1", 3), 3); err != nil {
		t.Fatal(err)
	}
	opened := storeEvents(s, SessionOpened)
	if !f.bodies[2].NewSession || len(opened) != 2 || opened[1].Payload.Rule != SessionEscalation {
		t.Fatalf("after an escalation the turn sent %+v and SessionOpened was %v; want a new session opened with reason escalation", f.bodies[2], opened)
	}
}

func TestRecoveryAdoptsACompletedRequest(t *testing.T) {
	s, f, ad, desk := turnStore(t)
	run := runIDFor("t-1", 1)
	f.reply = chatReply(handoffBlock("t-1", run), "0.3", "")
	s.mu.Lock()
	s.runs = append(s.runs, TaskRunRecord{ID: run, TaskID: "t-1", DeskID: desk, Attempt: 1, Status: RunStatusRunning,
		Invocation: ad.Mode(), RequestID: ad.RequestIDFor(run), StartedAt: time.Now().Unix()})
	s.mu.Unlock()
	f.seed(ad.RequestIDFor(run))
	if _, err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := waitForRun(t, s, run, RunStatusExited)
	if r.FailureSignature != "" || r.SessionID == "" || r.CostBasis != CostMeasured {
		t.Fatalf("the recovered turn closed as %+v; want the completed attempt a supervised run would have produced", r)
	}
	if len(f.bodies) != 0 {
		t.Fatalf("recovery sent %d new turn(s); it must poll the request it already has", len(f.bodies))
	}
}

// recover puts a task and its open run in the store, as a restart finds them, and reconciles.
func recoverRun(t *testing.T, s *MemStore, ad *AIMAdapter, desk, task string) string {
	t.Helper()
	run := runIDFor(task, 1)
	s.mu.Lock()
	s.tasks = append(s.tasks, TaskRecord{ID: task, DeskID: desk, Status: StatusRunning})
	s.runs = append(s.runs, TaskRunRecord{ID: run, TaskID: task, DeskID: desk, Attempt: 1, Status: RunStatusRunning,
		RequestID: ad.RequestIDFor(run), StartedAt: time.Now().Unix()})
	s.mu.Unlock()
	if _, err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestALostRequestIsRequeuedAtOnce(t *testing.T) {
	s, f, ad, desk := turnStore(t)
	ad.Deadline, ad.SettleFor = time.Hour, 100*time.Millisecond
	began := time.Now()
	run := recoverRun(t, s, ad, desk, "t-lost")
	r := waitForRun(t, s, run, RunStatusOrphaned)
	if took := time.Since(began); took < ad.SettleFor {
		t.Fatalf("the turn was given up after %s; a request of the old process may arrive for %s", took, ad.SettleFor)
	}
	orphaned := storeEvents(s, TaskOrphaned)
	s.mu.RLock()
	_, reason := s.sessionForLocked("t-lost", ad, VendorClaude, "", time.Now().Unix())
	s.mu.RUnlock()
	if len(orphaned) != 1 || orphaned[0].Payload.Rule != SigRequestLost || len(f.bodies) != 0 {
		t.Fatalf("an unknown request gave %v and %d new turn(s); want TaskOrphaned rule %s and none", orphaned, len(f.bodies), SigRequestLost)
	}
	if taskStatusOf(s, "t-lost") != StatusReady || r.FailureSignature != SigRequestLost || reason != SessionLostReason {
		t.Fatalf("the task is %s, the run %+v, next session reason %q; want READY, request-lost, and a new session", taskStatusOf(s, "t-lost"), r, reason)
	}
}

// TC-1325
func TestRecoveryAdoptsTheFallbackStep(t *testing.T) {
	s, f, ad, desk := turnStore(t)
	ad.SettleFor = 2 * time.Second
	run := runIDFor("t-step", 1)
	first, second := ad.RequestIDFor(run), stepRequestID(ad.RequestIDFor(run), 1)
	f.seed(first)
	f.failed = map[string]int{first: http.StatusBadGateway}
	f.reply = chatReply(handoffBlock("t-step", run), "0.3", "")
	recoverRun(t, s, ad, desk, "t-step")
	time.Sleep(30 * time.Millisecond) // the second step's request was still on its way
	if r := waitForRun(t, s, run, RunStatusRunning); r.FailureSignature != "" {
		t.Fatalf("the first step's failure was believed at once: %+v", r)
	}
	f.seed(second)
	if r := waitForRun(t, s, run, RunStatusExited); r.FailureSignature != "" || r.RequestID != second || len(f.bodies) != 0 {
		t.Fatalf("recovery closed the run as %+v after %d new turn(s); want the result of %s", r, len(f.bodies), second)
	}
}

// TC-1326
func TestRecoveryWaitsForTheGateway(t *testing.T) {
	s, f, ad, desk := turnStore(t)
	ad.SettleFor, ad.SendWithin = time.Millisecond, time.Millisecond
	run := runIDFor("t-wait", 1)
	f.seed(ad.RequestIDFor(run))
	f.lostAsks, f.unauthorized = 40, 20
	f.reply = chatReply(handoffBlock("t-wait", run), "0.3", "")
	recoverRun(t, s, ad, desk, "t-wait")
	if r := waitForRun(t, s, run, RunStatusExited); r.FailureSignature != "" || len(storeEvents(s, TaskOrphaned)) != 0 {
		t.Fatalf("a gateway that was away at boot closed the run as %+v; want its result once it is back", r)
	}
	// A quota failure that ai-manager stored ends as it does when supervised: READY, no turn lost.
	s, f, ad, desk = turnStore(t)
	ad.SettleFor = time.Millisecond
	run = runIDFor("t-quota", 1)
	f.seed(ad.RequestIDFor(run))
	f.status, f.reply = http.StatusTooManyRequests, `{"error":"weekly limit"}`
	recoverRun(t, s, ad, desk, "t-quota")
	waitForRun(t, s, run, RunStatusExited)
	for end := time.Now().Add(3 * time.Second); taskStatusOf(s, "t-quota") != StatusReady && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if got := taskStatusOf(s, "t-quota"); got != StatusReady || len(storeEvents(s, TaskOrphaned)) != 0 {
		t.Fatalf("a stored quota failure left the task %s with %d orphan event(s); want READY and none", got, len(storeEvents(s, TaskOrphaned)))
	}
}

func TestThePromptAndReplyOutliveTheSession(t *testing.T) {
	s, f, ad, desk := turnStore(t)
	ctx := context.Background()
	f.reply = chatReply("my notes\n"+handoffBlock("t-1", runIDFor("t-1", 1)), "0.1", "")
	if _, err := s.superviseRun(ctx, ad, desk, turnCleared(t, s, desk, "t-1", 1), 1); err != nil {
		t.Fatal(err)
	}
	f.submit = http.StatusGone
	if _, err := s.superviseRun(ctx, ad, desk, turnCleared(t, s, desk, "t-1", 2), 2); err != nil {
		t.Fatal(err)
	}
	if lost := storeEvents(s, SessionLost); len(lost) != 1 {
		t.Fatalf("the 410 gave %d SessionLost event(s), want 1", len(lost))
	}
	s.mu.RLock()
	prompt, reply := s.artifacts[runIDFor("t-1", 1)+"-prompt"], s.artifacts[runIDFor("t-1", 1)+"-reply"]
	s.mu.RUnlock()
	if prompt.Kind != ArtifactPrompt || prompt.Body == "" || reply.Kind != ArtifactReply || reply.Body[:8] != "my notes" {
		t.Fatalf("after the session was lost the store holds prompt %+v and reply %+v; both must outlive it (BR-41)", prompt, reply)
	}
}

func waitForRun(t *testing.T, s *MemStore, id, status string) TaskRunRecord {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.RLock()
		for _, r := range s.runs {
			if r.ID == id && r.Status == status {
				s.mu.RUnlock()
				return r
			}
		}
		s.mu.RUnlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("run %s never reached %s", id, status)
	return TaskRunRecord{}
}

func taskStatusOf(s *MemStore, id string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.tasks {
		if t.ID == id {
			return t.Status
		}
	}
	return ""
}
