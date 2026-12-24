package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// D-164: a pull request too large for ai-manager was sent again without end, and the runs that left
// grew into one transaction the database could never finish.

func TestALargeDiffLeavesRoomInTheRequest(t *testing.T) {
	var files []ghFile
	for i := range 400 {
		files = append(files, ghFile{Filename: fmt.Sprintf("web/f%03d.vue", i), Status: "modified",
			Patch: strings.Repeat("+<a href=\"x\">&</a>\n", 100)}) // JSON makes this text much longer
	}
	files = append(files, ghFile{Filename: "small.go", Status: "added", Patch: "+package small"})
	diff, rendered := renderDiffN(files)
	sent, _ := json.Marshal(diff)
	if len(sent) > ghDiffMax+8<<10 || rendered == 0 || rendered >= len(files) {
		t.Fatalf("the diff takes %d bytes of the request with %d of %d files; want at most %d and some files left out", len(sent), rendered, len(files), ghDiffMax+8<<10)
	}
	if !strings.Contains(diff, "--- small.go (added)\n+package small") {
		t.Error("a small file after the large ones is not shown; want it, there is room")
	}
	left := len(files) - rendered
	if want := fmt.Sprintf("NOT SHOWN: %d of %d files", left, len(files)); !strings.Contains(diff, want) || !strings.Contains(diff, fmt.Sprintf("- and %d more", left-ghDiffNamed)) {
		t.Errorf("the diff does not say %q and how many more; its end is %q", want, diff[len(diff)-200:])
	}
}

func TestARequestThatIsTooLargeIsNotSentAgain(t *testing.T) {
	e := newPool(t, "w1=1", "3")
	e.g.body["w1"] = "request body exceeds MAX_REQUEST_KB (256 KiB)"
	e.g.set(e.g.chat, "w1", http.StatusRequestEntityTooLarge)
	id := e.light()
	if err := e.start(id); err != nil {
		t.Fatal(err)
	}
	waitForRun(t, e.MemStore, runIDFor(id, 1), RunStatusExited)
	time.Sleep(50 * time.Millisecond) // the move back to READY came right after the run's end
	e.mu.RLock()
	card := e.taskByIDLocked(id).Clone()
	e.mu.RUnlock()
	if card.Status != StatusFailed || card.BlockReason != reasonTooLarge {
		t.Fatalf("a 413 left the card %s with %q; want FAILED with %q, or it is sent again for ever", card.Status, card.BlockReason, reasonTooLarge)
	}
	if e.resting("w1") {
		t.Error("a 413 made the worker rest; want no rest, the request is at fault")
	}
	// A person may start it again, and then the old reason goes.
	e.g.set(e.g.chat, "w1", 0)
	e.moveTaskByID(id, StatusReady, MoveRetry)
	e.mustStart(id)
	e.complete(id)
	e.mu.RLock()
	defer e.mu.RUnlock()
	if got := e.taskByIDLocked(id).BlockReason; got == reasonTooLarge {
		t.Errorf("after a good attempt the card still says %q", got)
	}
}

// A 413 can also answer the preparation of a workspace. There the rest is what moves the start on.
func TestA413WhilePreparingEndsTheStart(t *testing.T) {
	e := newPool(t, "w1=1", "3")
	e.g.set(e.g.admin, "w1", http.StatusRequestEntityTooLarge)
	id := e.light()
	e.mustStart(id)
	if e.on(id) != "profile" || !e.resting("w1") {
		t.Errorf("the card runs on %s, w1 rests: %v; want the profile and a rest, or the same worker is asked again at once", e.on(id), e.resting("w1"))
	}
}

func TestATooLargeDesignReviewKeepsItsReason(t *testing.T) {
	_, s, desk := plannedProduct(t)
	id := productTasks(s, desk)[0].ID
	s.mu.Lock()
	c := s.taskByIDLocked(id)
	c.Kind, c.Status = TaskKindReview, StatusRunning
	s.startRun(TaskRunRecord{ID: runIDFor(id, 1), TaskID: id, DeskID: desk, Attempt: 1, Status: RunStatusRunning})
	s.mu.Unlock()
	err := fmt.Errorf("%w: no", ErrRequestTooLarge)
	s.finishRun(desk, id, runIDFor(id, 1), Attempt{}, err)
	s.backToReady(id, err)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if c := s.taskByIDLocked(id); c.Status != StatusFailed || c.BlockReason != reasonTooLarge {
		t.Errorf("the design review is %s with %q; want FAILED with %q", c.Status, c.BlockReason, reasonTooLarge)
	}
}

// smallGraph is a database whose transaction expires after limit statements.
type smallGraph struct {
	mu       sync.Mutex
	limit, n int
	tasks    bool // a Task was stored
	orphan   bool // a run was stored before any Task
	staged   []string
	stored   map[string]int
}

func (g *smallGraph) handler(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/v1/begin/"):
		g.n, g.staged = 0, nil
		w.Header().Set("arcadedb-session-id", "AS-small")
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(r.URL.Path, "/api/v1/rollback/"):
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(r.URL.Path, "/api/v1/commit/"):
		for _, k := range g.staged {
			g.stored[k]++
		}
		g.staged = nil
		w.WriteHeader(http.StatusNoContent)
	default:
		if g.n++; g.n > g.limit {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"Remote transaction not found or expired","exception":"com.arcadedb.exception.TransactionException"}`)
			return
		}
		var b struct {
			Command string         `json:"command"`
			Params  map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		switch f := strings.Fields(b.Command); {
		case f[0] == "UPDATE":
			g.staged = append(g.staged, f[1]+"/"+fmt.Sprint(b.Params["__id"]))
			g.tasks = g.tasks || f[1] == "Task"
			g.orphan = g.orphan || f[1] == "TaskRun" && !g.tasks
		case strings.HasPrefix(b.Command, "INSERT INTO Event"):
			g.staged = append(g.staged, fmt.Sprintf("Event/%v", b.Params["seq"]))
		}
		io.WriteString(w, `{"result":[]}`)
	}
}

func TestABacklogOfRunsIsStoredInSmallTransactions(t *testing.T) {
	g := &smallGraph{limit: 400, stored: map[string]int{}}
	s, ms, desk := arcadeOver(t, g.handler)
	task := productTasks(ms, desk)[0].ID
	const runs, cards = 300, 200
	ms.mu.Lock()
	for i := range cards {
		c := ms.taskByIDLocked(task).Clone()
		c.ID = fmt.Sprintf("late-%03d", i)
		ms.tasks = append(ms.tasks, c)
	}
	ms.slices = map[string]SliceRecord{}
	for i := range runs {
		d := fmt.Sprintf("dg-%03d", i)
		ms.slices[d] = SliceRecord{Digest: d, TaskID: task, DeskID: desk, Attempt: i + 1, Rendered: strings.Repeat("x", 100)}
		ms.startRun(TaskRunRecord{ID: runIDFor(task, i+1), TaskID: task, DeskID: desk, Attempt: i + 1, Status: RunStatusExited, SliceDigest: d})
	}
	ms.mu.Unlock()
	if err := persistOnce(t, s, ms, desk, 9001); err == nil || waitingN(s) != 1 {
		t.Fatalf("one transaction with everything: err %v, waiting %d; want it to expire and wait", err, waitingN(s))
	}
	for range 5 {
		s.tryHead(context.Background())
	}
	if _, _, rejected := s.Waiting(); waitingN(s) != 0 || rejected != 0 {
		t.Fatalf("waiting %d, set aside %d; want the queue empty and nothing lost", waitingN(s), rejected)
	}
	for i := range runs {
		for _, k := range []string{"TaskRun/" + runIDFor(task, i+1), fmt.Sprintf("ContextSlice/dg-%03d", i)} {
			if g.stored[k] != 1 {
				t.Fatalf("%s was stored %d times; want once", k, g.stored[k])
			}
		}
	}
	for i := range cards {
		if k := fmt.Sprintf("Task/late-%03d", i); g.stored[k] != 1 {
			t.Fatalf("%s was stored %d times; want once", k, g.stored[k])
		}
	}
	if g.stored["Event/9001"] != 1 || g.orphan {
		t.Errorf("the event was stored %d times, a run came before its card: %v; want once and false", g.stored["Event/9001"], g.orphan)
	}
	if s.batch != nil {
		t.Error("the limit of the retry is still on; want it off for an ordinary write")
	}
}
