package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// v0.40.2: a board move hung for minutes on a production instance. The scheduler's
// background write held the ArcadeStore lock while it rewrote every desk, task,
// run and context slice in the floor -- an existence probe per citation edge --
// against a slow database, and every handler and the question sweep queued
// behind it. These pin the three halves of the fix against a fake ArcadeDB.

// fakeGraph is an ArcadeDB that answers every statement with an empty result
// and records what it was sent.
type fakeGraph struct {
	mu         sync.Mutex
	stmts      []string
	failCommit bool
}

func (g *fakeGraph) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/v1/begin/"):
		w.Header().Set("arcadedb-session-id", "AS-fake")
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(r.URL.Path, "/api/v1/commit/"):
		g.mu.Lock()
		fail := g.failCommit
		g.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"Remote transaction not found or expired"}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(r.URL.Path, "/api/v1/rollback/"):
		w.WriteHeader(http.StatusNoContent)
	default:
		var body struct {
			Command string `json:"command"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.mu.Lock()
		g.stmts = append(g.stmts, strings.Join(strings.Fields(body.Command), " "))
		g.mu.Unlock()
		io.WriteString(w, `{"result":[]}`)
	}
}

// take returns the statements sent since the last take, and forgets them.
func (g *fakeGraph) take() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.stmts
	g.stmts = nil
	return out
}

func countPrefix(stmts []string, prefix string) int {
	n := 0
	for _, s := range stmts {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// arcadeOver puts an ArcadeStore over a planned MemStore without the boot path,
// which would apply the schema against the fake.
func arcadeOver(t *testing.T, h http.HandlerFunc) (*ArcadeStore, *MemStore, string) {
	t.Helper()
	_, ms, desk := plannedProduct(t)
	return &ArcadeStore{arc: testArcade(t, h), tenant: "t-writes", proj: ms}, ms, desk
}

func persistOnce(t *testing.T, s *ArcadeStore, ms *MemStore, desk string, seq int) error {
	t.Helper()
	f, err := ms.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persist(context.Background(), Result{Floor: f,
		NewEvents: []Event{{Seq: seq, Type: TaskMoved, DeskID: desk}}})
}

func TestAPersistWritesOnlyTheRecordsThatChanged(t *testing.T) {
	g := &fakeGraph{}
	s, ms, desk := arcadeOver(t, g.handler)
	tasks := productTasks(ms, desk)
	if len(tasks) == 0 {
		t.Fatal("the planned product has no tasks")
	}

	if err := persistOnce(t, s, ms, desk, 9001); err != nil {
		t.Fatalf("first persist: %v", err)
	}
	if n := countPrefix(g.take(), "UPDATE Task "); n < len(tasks) {
		t.Fatalf("the first persist upserted %d Task vertices; want at least the %d planned", n, len(tasks))
	}

	// Nothing changed: the event is the only thing to write.
	if err := persistOnce(t, s, ms, desk, 9002); err != nil {
		t.Fatalf("second persist: %v", err)
	}
	second := g.take()
	if n := countPrefix(second, "UPDATE "); n != 0 {
		t.Fatalf("a persist with nothing changed sent %d upsert(s); want 0 -- every write rewrote the whole floor, "+
			"which is what held the store lock for minutes on a slow database", n)
	}
	if n := countPrefix(second, "INSERT INTO Event"); n != 1 {
		t.Fatalf("a persist with one event inserted %d event(s); want 1", n)
	}

	// One task changed: that task, and nothing else of the task graph.
	setStatus(ms, tasks[0].ID, StatusReady)
	if err := persistOnce(t, s, ms, desk, 9003); err != nil {
		t.Fatalf("third persist: %v", err)
	}
	if n := countPrefix(g.take(), "UPDATE Task "); n != 1 {
		t.Fatalf("one changed task produced %d Task upsert(s); want exactly 1", n)
	}

	// A commit that fails must not leave the record marked as written.
	setStatus(ms, tasks[0].ID, StatusPending)
	g.mu.Lock()
	g.failCommit = true
	g.mu.Unlock()
	if err := persistOnce(t, s, ms, desk, 9004); !errors.Is(err, errWaiting) {
		t.Fatalf("a persist whose commit failed: %v; want errWaiting", err)
	}
	g.take()
	g.mu.Lock()
	g.failCommit = false
	g.mu.Unlock()
	s.tryHead(context.Background())
	if n := waitingN(s); n != 0 {
		t.Fatalf("%d write(s) still wait after the retry", n)
	}
	if n := countPrefix(g.take(), "UPDATE Task "); n != 1 {
		t.Fatalf("after a failed commit the next persist upserted %d Task(s); want 1 -- "+
			"a write that never landed was forgotten as if it had", n)
	}
}

func TestABackgroundWriteReleasesTheStoreLockWhenTheGraphStalls(t *testing.T) {
	release := make(chan struct{})
	h := func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/begin/"):
			w.Header().Set("arcadedb-session-id", "AS-slow")
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, "/api/v1/rollback/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			select { // a database that answers, eventually
			case <-release:
			case <-time.After(3 * time.Second):
			}
			io.WriteString(w, `{"result":[]}`)
		}
	}
	s, ms, desk := arcadeOver(t, h)
	t.Cleanup(func() { close(release) }) // before srv.Close; see TestArcadeQueryHonoursTheContextDeadline

	old := backgroundPersistBudget
	backgroundPersistBudget = 150 * time.Millisecond
	t.Cleanup(func() { backgroundPersistBudget = old })

	f, _ := ms.Snapshot(context.Background())
	start := time.Now()
	err := s.persistBackground(context.Background(), Result{Floor: f,
		NewEvents: []Event{{Seq: 9101, Type: TaskMoved, DeskID: desk}}})
	elapsed := time.Since(start)
	if err != nil || waitingN(s) != 1 {
		t.Fatalf("a background write against a stalled database: err %v, waiting %d; want it kept", err, waitingN(s))
	}
	if elapsed > 2*time.Second {
		t.Fatalf("the background write held the store lock for %s against a stalled database; "+
			"want it bounded by backgroundPersistBudget, or a board move waits behind it", elapsed)
	}
	if !s.mu.TryLock() {
		t.Fatal("the store lock is still held after the background write gave up")
	}
	s.mu.Unlock()
}

func TestAManualPassPublishesItsReadiesAsOneWrite(t *testing.T) {
	_, s, desk := plannedProduct(t)
	tasks := productTasks(s, desk)
	if len(tasks) < 2 {
		t.Fatalf("the plan has %d tasks; this case needs two", len(tasks))
	}
	var writes [][]Event
	s.SetOnWrite(func(r Result) { writes = append(writes, r.NewEvents) })

	a, b := tasks[0].ID, tasks[1].ID
	setStatus(s, a, StatusPending)
	setStatus(s, b, StatusPending)
	both := ScheduleDecision{Ready: []Dispatch{{TaskID: a, DeskID: desk}, {TaskID: b, DeskID: desk}}}
	s.readyPending(both)
	if len(writes) != 1 || len(writes[0]) != 2 {
		t.Fatalf("a pass that readied two cards published %d write(s); want 1 carrying both moves -- "+
			"one transaction per card multiplies the time the store lock is held", len(writes))
	}

	// Both are READY now: the same decision again moves nothing and writes nothing.
	writes = nil
	s.readyPending(both)
	if len(writes) != 0 {
		t.Fatalf("a pass that moved nothing published %d write(s); want 0", len(writes))
	}
}

// v0.104.5: the sweeps opened an empty transaction every tick, so a network
// outage was logged as a review that could not be finished when there was none.
func TestASweepThatFindsNothingOpensNoTransaction(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	g := &fakeGraph{}
	s, ms, desk := arcadeOver(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		g.handler(w, r)
	})
	ctx := context.Background()
	for name, sweep := range map[string]func() (Result, error){
		"FinishMergedReviews":    func() (Result, error) { return s.FinishMergedReviews(ctx) },
		"CancelMergedBlockedE2E": func() (Result, error) { return s.CancelMergedBlockedE2E(ctx) },
		"ExpireQuestions":        func() (Result, error) { return s.ExpireQuestions(ctx, 1) },
	} {
		if _, err := sweep(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if calls != 0 {
			t.Fatalf("%s found nothing and still sent %d request(s) to the database; want 0", name, calls)
		}
	}
	// A result that carries something still goes to the graph.
	if err := persistOnce(t, s, ms, desk, 9201); err != nil {
		t.Fatalf("persist: %v", err)
	}
	if n := countPrefix(g.take(), "INSERT INTO Event"); n != 1 {
		t.Fatalf("a result with one event inserted %d event(s); want 1", n)
	}
}

// The start-up read of the frozen slices ran a production database out of heap:
// one query asked for every slice with the whole text each attempt was sent.
func TestTheBootReadsSlicesInPagesAndLeavesTheirText(t *testing.T) {
	const total = slicePage + 3
	var stmts []string
	h := func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Command string         `json:"command"`
			Params  map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		stmts = append(stmts, body.Command)
		var rows []map[string]any
		for i := 0; i < total && len(rows) < slicePage; i++ {
			if id := fmt.Sprintf("d%04d", i); id > body.Params["lastId"].(string) {
				rows = append(rows, map[string]any{"id": id, "deskId": "p-1", "nodeCount": 2,
					"cites": []map[string]any{{"nodeId": "n1"}}})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": rows})
	}
	s := &ArcadeStore{arc: testArcade(t, h), tenant: "t-slices"}
	m := newProjection()
	if err := s.loadSlices(context.Background(), m); err != nil {
		t.Fatalf("loadSlices: %v", err)
	}
	if len(m.slices) != total || len(m.slices["d0202"].Cites) != 1 {
		t.Fatalf("%d slices loaded; want all %d with their citations", len(m.slices), total)
	}
	if len(stmts) != 2 {
		t.Fatalf("%d slices took %d queries; want 2 pages", total, len(stmts))
	}
	for _, q := range stmts {
		if strings.Contains(q, "rendered") || !strings.Contains(q, "LIMIT") {
			t.Fatalf("the boot asks for the text or for every slice at once: %s", q)
		}
	}
}

func TestALoadedSliceNeverOverwritesItsStoredText(t *testing.T) {
	g := &fakeGraph{}
	s, ms, desk := arcadeOver(t, g.handler)
	ms.slices["loaded"] = SliceRecord{Digest: "loaded", DeskID: desk}
	ms.slices["fresh"] = SliceRecord{Digest: "fresh", DeskID: desk, Rendered: "what the model was sent"}
	if err := persistOnce(t, s, ms, desk, 9001); err != nil {
		t.Fatalf("persist: %v", err)
	}
	var upserts, withText int
	for _, q := range g.take() {
		if strings.HasPrefix(q, "UPDATE ContextSlice ") {
			upserts++
			if strings.Contains(q, "rendered =") {
				withText++
			}
		}
	}
	if upserts != 2 || withText != 1 {
		t.Fatalf("%d slice upserts, %d with the text; want 2 and 1 -- an empty text would erase the stored one", upserts, withText)
	}
}
