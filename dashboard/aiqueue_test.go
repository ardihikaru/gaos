package main

// The AI work queue of the Pull requests page (D-172).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

const queueRepo = "loop/laundry-api"

// queueCardOn adds a card of p-1 (or another product) with a key and a status, and a run when run is set.
func queueCardOn(st *MemStore, product, id, key, status string, run *TaskRunRecord) {
	st.mu.Lock()
	defer st.mu.Unlock()
	role := roleReviewerBE
	if keyJob(key) == prJobUnitTest {
		role = "unit-test"
	}
	st.tasks = append(st.tasks, TaskRecord{ID: id, DeskID: product, WorkflowID: prWorkflowID(product), Title: "work " + id,
		Role: role, Status: status, DedupKey: key, AutoDispatch: true})
	if run != nil {
		run.ID, run.TaskID, run.DeskID, run.Attempt = "run-"+id, id, product, 1
		st.runs = append(st.runs, *run)
	}
}

func queueOf(t *testing.T, st *MemStore, products ...string) AIQueue {
	t.Helper()
	q, err := st.AIQueue(context.Background(), products)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func queueIDs(q AIQueue, part int) []string {
	var out []string
	for _, it := range q.Items {
		if it.Part == part {
			out = append(out, it.TaskID)
		}
	}
	return out
}

func TestTheAIQueuePutsEachCardInItsPart(t *testing.T) {
	st := NewMemStore(1)
	now := time.Now().Unix()
	open := func(ago int64) *TaskRunRecord { return &TaskRunRecord{Status: RunStatusRunning, StartedAt: now - ago} }
	ended := func(ago int64) *TaskRunRecord {
		return &TaskRunRecord{Status: RunStatusExited, StartedAt: now - ago - 60, EndedAt: now - ago}
	}
	add := func(id, key, status string, run *TaskRunRecord) { queueCardOn(st, "p-1", id, key, status, run) }
	add("q-new", queueRepo+"#1:pr-reviewer", StatusRunning, open(10))
	add("q-old", queueRepo+"#2:pr-reviewer-r2", StatusDispatched, open(500))
	add("q-begin", queueRepo+"#3:pr-reviewer", StatusReady, nil)
	add("q-wait", queueRepo+"#4:unit-test", StatusReady, nil)
	add("q-end", queueRepo+"#5:pr-reviewer", StatusReview, ended(60))
	add("q-end2", queueRepo+"#6:pr-reviewer-merged", StatusDone, ended(30))
	add("q-late", queueRepo+"#7:pr-reviewer", StatusReview, ended(queueFinishedFor+5))
	add("q-lost", queueRepo+"#11:pr-reviewer", StatusCanceled, open(90))
	add("q-hand", queueRepo+"#8:pr-reviewer", StatusDone, nil)
	add("q-pend", queueRepo+"#9:pr-reviewer", StatusPending, nil)
	// None of these is AI work on one pull request.
	for i, key := range []string{queueRepo + "#10:e2e-run", queueRepo + "#10:e2e-automation", "defect:QA-1:triage", bundlePrefix + "b1:planner",
		qaRunPrefix + "x#1:e2e-run", stagingCreatePrefix + "x#1:e2e-automation", plannerKeyPrefix + "x", ""} {
		add(fmt.Sprintf("q-no%d", i), key, StatusRunning, open(5))
	}
	queueCardOn(st, "p-2", "q-other", "loop/other#1:pr-reviewer", StatusRunning, open(5))
	st.mu.Lock()
	if st.starting == nil {
		st.starting = map[string]start{}
	}
	st.starting["q-begin"] = start{worker: "claude-a"}
	st.events = append(st.events, Event{Seq: len(st.events) + 1, Type: TaskMoved, At: now - 40, Payload: EventPayload{Task: "q-lost"}})
	st.mu.Unlock()

	q := queueOf(t, st, "p-1")
	for part, want := range [][]string{{"q-old", "q-new", "q-begin"}, {"q-wait"}, {"q-end2", "q-lost", "q-end"}} {
		if got := queueIDs(q, part); !slices.Equal(got, want) {
			t.Errorf("part %d has %v, want %v", part, got, want)
		}
	}
	for _, it := range q.Items {
		if it.TaskID == "q-begin" && (it.Worker != "claude-a" || it.Progress.State != aiStarting) {
			t.Errorf("a card that is being started is %+v", it)
		}
	}
	if got := queueIDs(queueOf(t, st, "p-1", "p-2"), queueWorking); !slices.Contains(got, "q-other") {
		t.Errorf("two products give %v, want the other product's card too", got)
	}
}

func TestTheAIQueueSaysWhatACardDoes(t *testing.T) {
	working := func(p AIProgress) AIQueueItem { return AIQueueItem{Progress: p} }
	done := func(state, status string) AIQueueItem {
		return AIQueueItem{Part: queueFinished, Progress: AIProgress{State: state, Status: status}}
	}
	held, posted := done(aiAnswered, StatusBlocked), done(aiAnswered, StatusReview)
	held.Attention, posted.Attention, posted.Posted = true, true, true
	again := done(aiFailed, StatusFailed) // posted once, run again, and failed
	again.Posted = true
	if _, got := queueNow(again); got != "Failed" {
		t.Errorf("a failed second run says %q, want Failed", got)
	}
	for want, it := range map[string]AIQueueItem{
		"Starting":                       working(AIProgress{State: aiStarting}),
		"Contacting ai-manager":          working(AIProgress{State: aiContacting}),
		"Sent to ai-manager":             working(AIProgress{State: aiPending}),
		"Waiting for a free slot":        working(AIProgress{State: aiPending, Last: aimPending}),
		"AI is working":                  working(AIProgress{State: aiProcessing, Last: aimProcessing}),
		"Failed":                         done(aiFailed, StatusReview),
		"No result":                      done(aiLost, StatusReview),
		"Asked a question":               done(aiAsked, StatusAwaitingInput),
		"Answered, then the card failed": done(aiAnswered, StatusFailed),
		"Answered, a person looks at it": held,
		"Review posted":                  posted,
		"Answered":                       done(aiAnswered, StatusDone),
	} {
		if _, got := queueNow(it); got != want {
			t.Errorf("the card says %q, want %q", got, want)
		}
	}

	// What a ready card waits for.
	e := newParallel(t, "2")
	id := e.light()
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", e.desk)
	wait := func(want string) {
		t.Helper()
		e.mu.RLock()
		defer e.mu.RUnlock()
		if got := e.queueWaitLocked(e.taskPtr(id)); got != want {
			t.Errorf("the ready card says %q, want %q", got, want)
		}
	}
	wait(queueWaitWorker)
	apiContextReady = func(*TaskRecord) bool { return false } // newParallel puts it back
	wait(queueWaitRead)
	apiContextReady = func(*TaskRecord) bool { return true }
	t.Setenv("GAOS_API_AUTORUN_DAILY", "1")
	other := e.light()
	e.mu.Lock()
	e.taskPtr(other).AutoAt = autoFixNow()
	e.mu.Unlock()
	wait(queueWaitCap)
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", "")
	wait(queueWaitPerson)
	t.Setenv("GAOS_RUNNER", "off")
	wait(queueWaitRunner)
	t.Setenv("GAOS_RUNNER", "on")
	wait(queueWaitWorker)
	e.mu.Lock()
	e.taskPtr(id).Role, e.taskPtr(id).DedupKey = "unit-test", queueRepo+"#1:unit-test"
	e.masterPtr(e.desk).UnitTestAgent = false
	e.mu.Unlock()
	wait(queueWaitPerson)
	switchAI(t, e.MemStore, false)
	wait(queueWaitAIOff)

	// The sheet and the queue name the worker with the same words.
	for want, p := range map[string]AIProgress{
		"claude-a":          {State: aiProcessing, Status: StatusRunning, Attempt: 1, Provider: "claude-a"},
		"backup provider 2": {State: aiProcessing, Status: StatusRunning, Attempt: 1, Provider: "claude-a", Step: 2},
	} {
		if got := queueRow(working(p), 1).Worker; got != want {
			t.Errorf("the queue names %q, want %q", got, want)
		}
		if got := buildLiveView("p-1", "c", p).Heading; got != "Attempt 1 · "+want {
			t.Errorf("the sheet says %q, want %q in it", got, want)
		}
	}
	for key, want := range map[string]string{"a/b#1:pr-reviewer": "Review", "a/b#1:pr-reviewer-r2": "Re-review 1",
		"a/b#1:pr-reviewer-merged": "Review at merge", "a/b#1:unit-test": "Unit tests"} {
		if got := queueWhat(key); got != want {
			t.Errorf("%s is %q, want %q", key, got, want)
		}
	}
}

func TestTheAIQueueCountsTheWorkers(t *testing.T) {
	e := newPool(t, "w1=2,w2=1", "3")
	workers := func(products ...string) string {
		t.Helper()
		var out []string
		for _, w := range queueOf(t, e.MemStore, products...).Workers {
			out = append(out, fmt.Sprintf("%s %d/%d %v", w.Name, w.Used, w.Places, w.Resting))
		}
		return strings.Join(out, ", ")
	}
	if got := workers(e.desk); got != "w1 0/2 false, w2 0/1 false" {
		t.Errorf("idle workers are %q", got)
	}
	id := e.light() // not a pull request's card: it takes a place all the same
	e.mustStart(id)
	e.wantOn(id, "w1")
	e.mu.Lock()
	e.rests = map[string]int64{"w2": autoFixNow() + 60}
	e.mu.Unlock()
	if got := workers(e.desk); got != "w1 1/2 false, w2 0/1 true" {
		t.Errorf("with one turn and one rest the workers are %q", got)
	}
	if got := workers(e.desk, e.desk); got != "w1 1/2 false, w2 0/1 true" {
		t.Errorf("two products list the shared workers as %q, want each once", got)
	}
	t.Setenv("GAOS_LIGHT_WORKERS", "")
	if got := workers(e.desk); got != "" {
		t.Errorf("without the setting the workers are %q, want none", got)
	}
}

type brokenQueue struct{ Store }

func (brokenQueue) AIQueue(context.Context, []string) (AIQueue, error) {
	return AIQueue{}, errors.New("sentence of the store")
}

func TestTheAIQueueOnThePage(t *testing.T) {
	e, _ := newReviewEnv(t)
	const path = "/ui/bo/prs/queue"
	if body := e.page(t, path); !strings.Contains(body, "Nothing is working or waiting.") || !strings.Contains(body, `hx-swap-oob="true"`) {
		t.Errorf("an empty queue answers %s", body)
	}
	now := time.Now().Unix()
	queueCardOn(e.st, "p-1", "q-run", queueRepo+"#50:pr-reviewer", StatusRunning,
		&TaskRunRecord{Status: RunStatusRunning, StartedAt: now - 125, Provider: "claude-a"})
	for i := range 11 {
		queueCardOn(e.st, "p-1", fmt.Sprintf("q-w%02d", i), fmt.Sprintf("%s#%d:pr-reviewer", queueRepo, 60+i), StatusReady, nil)
	}
	e.st.mu.Lock()
	e.st.taskPtr("q-run").Title = "<b>bold</b>\u202e token AKIAIOSFODNN7EXAMPLE"
	e.st.taskPtr("q-w00").Title = "<b>bold</b>\u202e title"
	e.st.mu.Unlock()
	body := e.page(t, path)
	for _, want := range []string{"1 working, 11 waiting", "claude-a", "2m 0", queueRepo + "#50", "and 6 more waiting", "&lt;b&gt;bold",
		`id="aq-q-run"`, `data-timing-open="ui/timing/p-1/q-run"`, `aria-label="Timeline of q-run"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the queue lacks %q", want)
		}
	}
	for _, bad := range []string{"<b>bold", "\u202e", "AKIAIOSFODNN7EXAMPLE", "Nothing is working"} {
		if strings.Contains(body, bad) {
			t.Errorf("the queue carries %q", bad)
		}
	}
	if n := strings.Count(body, "data-timing-open="); n != 1+queueWaitingRows {
		t.Errorf("%d timeline buttons, want %d", n, 1+queueWaitingRows)
	}
	if got := e.page(t, path+"?product=p-2"); strings.Contains(got, "q-run") || !strings.Contains(got, "queue?product=p-2") {
		t.Error("the product filter does not hold")
	}
	if !strings.Contains(e.page(t, "/ui/bo/prs"), `id="prsQueue"`) {
		t.Error("the page has no queue")
	}
	if strings.Contains(e.page(t, "/ui/bo/prs/live"), `id="prsQueue"`) {
		t.Error("the list's poll answers the queue too")
	}
	if rec := do(t, e.srv, "GET", path, nil); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusSeeOther {
		t.Errorf("signed out it answers %d", rec.Code)
	}

	e.srv.store = brokenQueue{e.st}
	if got := e.page(t, path); !strings.Contains(got, "The queue could not be read.") || strings.Contains(got, "sentence of the store") || strings.Contains(got, "Nothing is") {
		t.Errorf("a failed read answers %s", got)
	}

	ro := readOnlyTestServer(t)
	if rec := do(t, ro, "GET", path, nil, ro.auth.cookie(testReadOnlyEmail)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="prsQueue"`) {
		t.Errorf("a read-only account gets %d", rec.Code)
	}
}
