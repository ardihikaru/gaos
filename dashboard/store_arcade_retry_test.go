package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// D-145, docs/designs/persist-retry.md: a write that meets an outage waits and
// is tried again.

// flakyGraph is an ArcadeDB that keeps events per transaction, so a test can
// lose a request or a reply and then ask what was stored.
type flakyGraph struct {
	mu        sync.Mutex
	down      bool   // every request is cut
	loseReply bool   // the next commit lands and its reply is cut
	refuse    string // exception for an Event whose text contains "bad"
	readOnly  bool   // every write statement fails with an unknown error
	requests  int
	desks     []any // the desks' payloads, as written
	staged    []map[string]any
	events    []map[string]any
	block     chan struct{} // statements wait for it
}

func (g *flakyGraph) handler(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests++
	down, block := g.down, g.block
	g.mu.Unlock()
	if down {
		panic(http.ErrAbortHandler)
	}
	fail := func(exc string) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `{"error":"no","exception":%q,"detail":"no"}`, exc)
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/v1/ready"):
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(r.URL.Path, "/api/v1/begin/"):
		g.mu.Lock()
		g.staged = nil
		g.mu.Unlock()
		w.Header().Set("arcadedb-session-id", "AS-flaky")
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(r.URL.Path, "/api/v1/commit/"):
		g.mu.Lock()
		g.events = append(g.events, g.staged...)
		g.staged = nil
		lose := g.loseReply
		g.loseReply = false
		g.mu.Unlock()
		if lose {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(r.URL.Path, "/api/v1/rollback/"):
		w.WriteHeader(http.StatusNoContent)
	default:
		if block != nil {
			<-block
		}
		var b struct {
			Command string         `json:"command"`
			Params  map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		cmd := strings.Join(strings.Fields(b.Command), " ")
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case strings.HasPrefix(cmd, "SELECT type, entityId, payload FROM Event"):
			rows := []map[string]any{}
			for _, e := range g.events {
				if e["seq"] == b.Params["seq"] {
					rows = append(rows, map[string]any{"type": e["ty"], "entityId": e["eid"], "payload": e["p"]})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": rows})
		case strings.HasPrefix(cmd, "SELECT"):
			io.WriteString(w, `{"result":[]}`)
		case g.readOnly:
			fail("com.example.DiskFullException")
		case strings.HasPrefix(cmd, "INSERT INTO Event"):
			text, _ := b.Params["p"].(map[string]any)["text"].(string)
			if g.refuse != "" && strings.Contains(text, "bad") {
				fail(g.refuse)
				return
			}
			for _, e := range g.events {
				if e["seq"] == b.Params["seq"] {
					fail("com.arcadedb.exception.DuplicatedKeyException")
					return
				}
			}
			g.staged = append(g.staged, b.Params)
			io.WriteString(w, `{"result":[]}`)
		case strings.HasPrefix(cmd, "UPDATE Agent"):
			io.WriteString(w, `{"result":[{"count":1}]}`)
		default:
			if strings.HasPrefix(cmd, "UPDATE Workflow ") {
				g.desks = append(g.desks, b.Params)
			}
			io.WriteString(w, `{"result":[]}`)
		}
	}
}

func (g *flakyGraph) set(f func()) { g.mu.Lock(); defer g.mu.Unlock(); f() }

func (g *flakyGraph) texts() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []string{}
	for _, e := range g.events {
		out = append(out, fmt.Sprintf("%v %v", e["seq"], e["p"].(map[string]any)["text"]))
	}
	return out
}

// addEvent is the smallest mutation: one event through the projection.
func addEvent(s *ArcadeStore, text string) (Result, error) {
	return s.mutate(context.Background(), addsEvent(s, text))
}

func addsEvent(s *ArcadeStore, text string) func() (Result, error) {
	return func() (Result, error) {
		s.proj.mu.Lock()
		defer s.proj.mu.Unlock()
		return s.proj.result("Done.", s.proj.emit(NoteEventForTest, s.proj.desks[0].ID, text, KindInfo, EventPayload{})), nil
	}
}

// NoteEventForTest is any declared type; the reducer ignores what it carries.
const NoteEventForTest = KnowledgeInjected

func drainAll(s *ArcadeStore) {
	for s.tryHead(context.Background()) {
	}
}

func waitingN(s *ArcadeStore) int { n, _, _ := s.Waiting(); return n }

func wantTexts(t *testing.T, g *flakyGraph, base int, want ...string) {
	t.Helper()
	for i := range want {
		want[i] = fmt.Sprintf("%d %s", base+i+1, want[i])
	}
	if got := g.texts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the graph holds %q; want %q", got, want)
	}
}

func TestAnOutageKeepsTheWriteAndTheDrainStoresItOnceInOrder(t *testing.T) {
	g := &flakyGraph{down: true}
	s, ms, _ := arcadeOver(t, g.handler)
	var tapped []int
	s.SetCommitTap(func(e Event) { tapped = append(tapped, e.Seq) })
	base := ms.seq
	for _, x := range []string{"one", "two", "three"} {
		if _, err := addEvent(s, x); err != nil {
			t.Fatalf("%s: a mutation during an outage failed: %v", x, err)
		}
	}
	if n, since, _ := s.Waiting(); n != 3 || since.IsZero() || len(tapped) != 0 {
		t.Fatalf("waiting = %d since %v, tapped %v; want 3 waiting and nothing reported as stored", n, since, tapped)
	}
	drainAll(s)
	if waitingN(s) != 3 {
		t.Fatal("a drain against a database that is away emptied the queue")
	}

	// A parked cursor: the drain must store the present desks, not the past.
	g.set(func() { g.down = false })
	ms.mu.Lock()
	ms.replayAtSeq = 0
	ms.desks[0].Name = "the present name"
	ms.mu.Unlock()
	drainAll(s)
	wantTexts(t, g, base, "one", "two", "three")
	if waitingN(s) != 0 || len(tapped) != 3 {
		t.Fatalf("after the drain: waiting %d, tapped %v; want 0 and three events", waitingN(s), tapped)
	}
	if b, _ := json.Marshal(g.desks); !strings.Contains(string(b), "the present name") {
		t.Fatal("the drain wrote the floor the replay cursor shows, not the live one")
	}
	if _, err := addEvent(s, "four"); err != nil || waitingN(s) != 0 {
		t.Fatalf("a mutation after the outage: %v, waiting %d", err, waitingN(s))
	}
	wantTexts(t, g, base, "one", "two", "three", "four")
}

func TestACommitWhoseReplyWasLostIsNotWrittenAgain(t *testing.T) {
	g := &flakyGraph{loseReply: true}
	s, ms, _ := arcadeOver(t, g.handler)
	tapped := 0
	s.SetCommitTap(func(Event) { tapped++ })
	base := ms.seq
	if _, err := addEvent(s, "landed"); err != nil || waitingN(s) != 1 {
		t.Fatalf("err %v, waiting %d; want the write to wait", err, waitingN(s))
	}
	_, _ = addEvent(s, "next")
	drainAll(s)
	wantTexts(t, g, base, "landed", "next")
	if _, _, rej := s.Waiting(); rej != 0 || tapped != 2 {
		t.Fatalf("set aside %d, tapped %d; want 0 and 2", rej, tapped)
	}

	// A different event under the same number is not taken for this one.
	g.set(func() { g.down = true })
	_, _ = addEvent(s, "mine")
	g.set(func() {
		g.down = false
		g.events = append(g.events, map[string]any{"seq": float64(base + 3), "ty": string(NoteEventForTest),
			"eid": ms.desks[0].ID, "p": map[string]any{"text": "somebody else's"}})
	})
	drainAll(s)
	if _, _, rej := s.Waiting(); rej != 1 || waitingN(s) != 0 {
		t.Fatalf("set aside %d, waiting %d; want the colliding write set aside and counted", rej, waitingN(s))
	}
}

func TestARefusedWriteIsReturnedAndNeverBlocksTheQueue(t *testing.T) {
	g := &flakyGraph{refuse: "com.arcadedb.exception.ValidationException"}
	s, ms, _ := arcadeOver(t, g.handler)
	if _, err := addEvent(s, "bad now"); err == nil || errors.Is(err, errWaiting) || waitingN(s) != 0 {
		t.Fatalf("a refused write: err %v, waiting %d; want its own error and an empty queue", err, waitingN(s))
	}
	base := ms.seq
	g.set(func() { g.down = true })
	for _, x := range []string{"a", "bad", "c"} {
		_, _ = addEvent(s, x)
	}
	g.set(func() { g.down = false })
	drainAll(s)
	if got := g.texts(); len(got) != 2 || got[0] != fmt.Sprintf("%d a", base+1) || got[1] != fmt.Sprintf("%d c", base+3) {
		t.Fatalf("the graph holds %q; want a and c", got)
	}
	if n, _, rej := s.Waiting(); n != 0 || rej != 1 {
		t.Fatalf("waiting %d, set aside %d; want 0 and 1", n, rej)
	}
}

func TestAnUnknownErrorIsSetAsideOnlyWhenTheDatabaseTakesOtherWrites(t *testing.T) {
	g := &flakyGraph{refuse: "com.example.NeverSeenException"}
	s, _, _ := arcadeOver(t, g.handler)
	_, _ = addEvent(s, "bad")
	_, _ = addEvent(s, "good")
	if waitingN(s) != 2 {
		t.Fatalf("waiting %d; want an unknown error to keep the write", waitingN(s))
	}
	// Nothing can be written: no write is to blame, however often it fails.
	g.set(func() { g.readOnly = true })
	for range waitingStrikes + 5 {
		s.tryHead(context.Background())
	}
	if n, _, rej := s.Waiting(); n != 2 || rej != 0 {
		t.Fatalf("with a database that takes nothing: waiting %d, set aside %d; want 2 and 0", n, rej)
	}
	g.set(func() { g.readOnly = false })
	for range waitingStrikes - 1 {
		s.tryHead(context.Background())
	}
	if waitingN(s) != 2 {
		t.Fatal("the write was set aside too early")
	}
	drainAll(s)
	if n, _, rej := s.Waiting(); n != 0 || rej != 1 || len(g.texts()) != 1 {
		t.Fatalf("waiting %d, set aside %d, stored %q; want the good one stored", n, rej, g.texts())
	}
}

func TestWhileWritesWaitNothingCallsOrWaitsForTheDatabase(t *testing.T) {
	g := &flakyGraph{down: true}
	s, _, _ := arcadeOver(t, g.handler)
	_, _ = addEvent(s, "first")
	g.set(func() { g.requests = 0 })
	for range 50 {
		if _, err := addEvent(s, "more"); err != nil {
			t.Fatal(err)
		}
	}
	if g.requests != 0 {
		t.Fatalf("%d request(s) were sent while a write waits; want 0", g.requests)
	}

	// A write in the middle of its I/O holds mu; the page and /healthz do not wait for it.
	block := make(chan struct{})
	g.set(func() { g.down, g.block = false, block })
	done := make(chan struct{})
	go func() { s.tryHead(context.Background()); close(done) }()
	for s.mu.TryLock() {
		s.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	srv, _ := newTestServer(t)
	srv.store = s
	start := time.Now()
	if w := do(t, srv, "GET", "/healthz", nil); !strings.Contains(w.Body.String(), `"waitingWrites":51`) {
		t.Errorf("healthz = %s; want 51 waiting writes", w.Body)
	}
	do(t, srv, "GET", "/ui/needs", nil)
	if d := time.Since(start); d > time.Second {
		t.Errorf("healthz and a page took %s while a write was under way", d)
	}
	close(block)
	<-done

	s.mu.Lock()
	s.waiting = make([]waitingWrite, waitingMax)
	s.mu.Unlock()
	if _, err := addEvent(s, "over"); !errors.Is(err, errWaiting) {
		t.Fatalf("a mutation past the limit: %v; want errWaiting", err)
	}
}

func TestACallerThatActsOutsideNeedsTheGraphFirst(t *testing.T) {
	ctx := context.Background()
	g := &flakyGraph{down: true}
	s, ms, desk := arcadeOver(t, g.handler)

	// The write that meets the outage is kept, and still reported as failed.
	if _, err := s.mutateDurable(ctx, addsEvent(s, "x")); !errors.Is(err, errWaiting) || waitingN(s) != 1 {
		t.Fatalf("err %v, waiting %d; want errWaiting and the write kept", err, waitingN(s))
	}
	before := ms.seq
	task := productTasks(ms, desk)[0].ID
	for name, f := range map[string]func() error{
		"UseMergeConfirm": func() error { _, _, _, err := s.UseMergeConfirm(ctx, "h", "accept", time.Now()); return err },
		"SetMergeState minting": func() error {
			_, err := s.SetMergeState(ctx, desk, "k", MergePatch{Note: MergeMinting})
			return err
		},
		"SetPRAlerted":    func() error { _, err := s.SetPRAlerted(ctx, desk, "k", "a"); return err },
		"UpsertFixPR":     func() error { _, err := s.UpsertFixPR(durably(ctx), FixPR{ID: "f", ProductID: desk}); return err },
		"PolicySyncClaim": func() error { _, _, _, err := s.PolicySyncClaim(ctx); return err },
		"PlanAPICard":     func() error { _, _, _, err := s.PlanAPICard(ctx, desk, APICardIn{}, 1); return err },
		"PlanPolicyCard":  func() error { _, _, _, err := s.PlanPolicyCard(ctx, desk, PolicyEventIn{}, 1); return err },
		"AdoptAPICard":    func() error { _, _, err := s.AdoptAPICard(ctx, desk, task, APICardIn{}); return err },
		"AskExternal":     func() error { _, _, _, err := s.AskExternal(ctx, desk, ExternalAsk{}); return err },
		"ReportDefects":   func() error { _, _, err := s.ReportDefects(ctx, desk, DefectReportIn{}); return err },
		"the repository batch": func() error {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.persistRepositoryBatch(ctx, repositoryTaskBatch{ID: "b"}, Event{Seq: ms.seq + 1}, nil)
		},
	} {
		if err := f(); !errors.Is(err, errWaiting) {
			t.Errorf("%s while a write waits: %v; want errWaiting", name, err)
		}
	}
	if ms.seq != before || waitingN(s) != 1 {
		t.Errorf("seq %d -> %d, waiting %d; want nothing changed", before, ms.seq, waitingN(s))
	}

	ms.mu.Lock()
	evs := []Event{{Seq: ms.seq + 1, Type: ConversationPruned, DeskID: desk, Text: "p"}}
	seq := ms.seq
	ms.mu.Unlock()

	// A commit of unknown fate burns its numbers; one that is found is a success.
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.commitOutcomeLocked(ctx, evs, io.ErrUnexpectedEOF); err == nil || ms.seq != seq+1 {
		t.Errorf("unknown outcome: err %v, seq %d; want the error and %d", err, ms.seq, seq+1)
	}
	g.set(func() {
		g.down = false
		g.events = append(g.events, map[string]any{"seq": float64(seq + 1), "ty": string(ConversationPruned), "eid": desk, "p": map[string]any{"text": "p"}})
	})
	if err := s.commitOutcomeLocked(ctx, evs, io.ErrUnexpectedEOF); err != nil {
		t.Errorf("a commit that landed: %v; want success", err)
	}
}

func TestWaitingWritesAreShownAndTheLastDrainRunsAtShutdown(t *testing.T) {
	g := &flakyGraph{down: true}
	s, ms, _ := arcadeOver(t, g.handler)
	base := ms.seq
	_, _ = addEvent(s, "kept")
	srv, _ := newTestServer(t)
	srv.store = s
	page := func() string {
		req := httptest.NewRequest("GET", "/ui/needs", nil)
		for _, c := range boCookies() {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		srv.routes().ServeHTTP(w, req)
		return w.Body.String()
	}
	if w := do(t, srv, "GET", "/healthz", nil); w.Code != 200 {
		t.Fatalf("healthz = %d right after an outage began; want 200", w.Code)
	}
	if !strings.Contains(page(), "Saving is delayed") {
		t.Fatal("the page does not say that a write waits")
	}
	req := httptest.NewRequest("GET", "/", nil)
	for _, c := range boCookies() {
		req.AddCookie(c)
	}
	if v := srv.applyResult(req, Result{Toast: "Moved."}); v.Toast != "Moved. (not saved yet)" {
		t.Errorf("toast = %q", v.Toast)
	}
	s.mu.Lock()
	s.waiting[0].at = time.Now().Add(-waitingLate - time.Second)
	s.publishWaiting()
	s.mu.Unlock()
	if w := do(t, srv, "GET", "/healthz", nil); w.Code != 503 || !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatalf("healthz = %d %s after two minutes; want 503", w.Code, w.Body)
	}

	// The lock is busy for a moment, as after a slow last request.
	g.set(func() { g.down = false })
	s.mu.Lock()
	time.AfterFunc(50*time.Millisecond, s.mu.Unlock)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.Close(ctx)
	wantTexts(t, g, base, "kept")
	if w := do(t, srv, "GET", "/healthz", nil); w.Code != 200 || strings.Contains(page(), "Saving is delayed") {
		t.Fatalf("healthz = %d and the page still warns after the drain", w.Code)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	short, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	s.Close(short) // must return although the lock never comes free
}

func TestTheRetryLoopStoresTheQueueByItself(t *testing.T) {
	old := waitingTick
	waitingTick = 10 * time.Millisecond
	t.Cleanup(func() { waitingTick = old })
	g := &flakyGraph{down: true}
	s, ms, _ := arcadeOver(t, g.handler)
	base := ms.seq
	_, _ = addEvent(s, "kept")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.retryWaiting(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	g.set(func() { g.down = false })
	for end := time.Now().Add(5 * time.Second); waitingN(s) > 0 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	wantTexts(t, g, base, "kept")
}

// The whole thing against a real ArcadeDB, through a line that is cut at random
// before a request and after a commit.
func TestEveryMutationSurvivesALineThatIsCutAtRandom(t *testing.T) {
	arc := arcadeTestTarget(t)
	for seed := range int64(3) {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) { surviveCuts(t, arc, seed) })
	}
}

func surviveCuts(t *testing.T, arc *Arcade, seed int64) {
	tenant := fmt.Sprintf("t-persist-retry-%d", seed)
	s := newArcadeTestStore(t, arc, tenant).(*ArcadeStore)
	target, _ := url.Parse(arc.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var mu sync.Mutex
	rng := rand.New(rand.NewSource(seed))
	cut, cuts, lost, left := true, 0, 0, 0 // left: requests the present outage still swallows
	line := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if cut && left == 0 && rng.Intn(100) == 0 {
			left = 1 + rng.Intn(6)
		}
		before, after := cut && left > 0, cut && strings.Contains(r.URL.Path, "/commit/") && rng.Intn(3) == 0
		if before {
			cuts++
			left--
		} else if after {
			lost++
		}
		mu.Unlock()
		if before {
			panic(http.ErrAbortHandler)
		}
		if after {
			proxy.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		proxy.ServeHTTP(w, r)
	}))
	defer line.Close()
	flaky := *arc
	flaky.URL = line.URL
	s.arc = &flaky

	ctx := context.Background()
	masters, _ := s.Masters(ctx)
	planned := false
	for _, m := range masters {
		if m.ReadinessScore() < PlanFloor || len(m.Stories) == 0 {
			continue
		}
		d := WorkflowDraft{ProductID: m.ID, Goal: "retry", Stories: []string{m.Stories[0].ID}}
		if plan, err := s.PlanWorkflow(ctx, d); err == nil {
			if _, err := s.CreateWorkflow(ctx, d, plan); err != nil {
				t.Fatalf("CreateWorkflow: %v", err)
			}
			planned = true
		}
	}
	for i := range 60 {
		var err error
		if i%10 == 0 {
			_, err = s.Inject(ctx, masters[0].ID)
		} else {
			_, err = s.CreateProduct(ctx, ProductDraft{Name: fmt.Sprintf("Product %d", i)})
		}
		if err != nil {
			t.Fatalf("mutation %d: %v", i, err)
		}
		if i%2 == 0 {
			drainAll(s)
		}
	}
	mu.Lock()
	cut = false
	mu.Unlock()
	drainAll(s)
	if n, _, rej := s.Waiting(); n != 0 || rej != 0 {
		t.Fatalf("after the line came back: waiting %d, set aside %d", n, rej)
	}
	if !planned || cuts == 0 || lost == 0 {
		t.Fatalf("planned %v, %d request(s) and %d reply(s) lost: the test did not test anything", planned, cuts, lost)
	}

	again, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatalf("a fresh boot: %v", err)
	}
	want, got := s.proj.rawEvents(), again.proj.rawEvents()
	if len(want) != len(got) {
		t.Fatalf("the graph holds %d events; the process had %d", len(got), len(want))
	}
	for i := range want {
		if want[i].Seq != got[i].Seq || want[i].Type != got[i].Type || want[i].Text != got[i].Text {
			t.Fatalf("event %d: %d %s %q, want %d %s %q", i, got[i].Seq, got[i].Type, got[i].Text, want[i].Seq, want[i].Type, want[i].Text)
		}
	}
	state := func(x *ArcadeStore) (out []string) {
		for _, d := range x.proj.liveDesks() {
			for _, k := range x.proj.tasksSnapshot(d.ID) {
				out = append(out, k.ID+" "+k.Status)
			}
			out = append(out, d.ID+" "+d.Name)
		}
		return
	}
	if w, g := state(s), state(again); !reflect.DeepEqual(w, g) {
		t.Fatalf("a fresh boot shows\n%v\nwant\n%v", g, w)
	}
	t.Logf("%d requests and %d replies lost, %d events intact", cuts, lost, len(got))
}

// A lost reply leaves it unknown what the graph holds. A task that goes back to
// its old value meanwhile must still be written.
func TestALostReplyForgetsWhatTheGraphHolds(t *testing.T) {
	g := &fakeGraph{}
	s, ms, desk := arcadeOver(t, g.handler)
	id := productTasks(ms, desk)[0].ID
	setStatus(ms, id, StatusPending)
	if err := persistOnce(t, s, ms, desk, 9001); err != nil {
		t.Fatal(err)
	}
	setStatus(ms, id, StatusReady)
	g.mu.Lock()
	g.failCommit = true
	g.mu.Unlock()
	_ = persistOnce(t, s, ms, desk, 9002)
	s.mu.Lock()
	s.dropHead() // as if the event had been found in the graph
	s.mu.Unlock()
	setStatus(ms, id, StatusPending)
	g.mu.Lock()
	g.failCommit = false
	g.mu.Unlock()
	g.take()
	if err := persistOnce(t, s, ms, desk, 9003); err != nil {
		t.Fatal(err)
	}
	if n := countPrefix(g.take(), "UPDATE Task "); n != 1 {
		t.Fatalf("%d Task upsert(s) after the task went back; want 1: the graph may hold the other value", n)
	}
}

// An alert whose mark could not be stored is not sent, so the mark must not stay.
func TestAnAlertThatWasNotSentIsNotMarked(t *testing.T) {
	g := &flakyGraph{down: true}
	s, ms, desk := arcadeOver(t, g.handler)
	ms.mu.Lock()
	ms.pullRequests = map[string]PullRequest{"k": {Key: "k", ProductID: desk}}
	ms.mu.Unlock()
	if _, err := s.SetPRAlerted(context.Background(), desk, "k", "no-code"); !errors.Is(err, errWaiting) {
		t.Fatalf("err %v; want errWaiting", err)
	}
	if got := ms.alertedOf("k"); got != "" || waitingN(s) != 2 {
		t.Fatalf("alerted = %q, waiting %d; want the mark taken back, and both writes in order", got, waitingN(s))
	}
}

// The inbox worker reads the projection; an answer that is only there must not leave.
func TestAnAnswerLeavesOnlyOnceItIsStored(t *testing.T) {
	g := &flakyGraph{}
	s, _, desk := arcadeOver(t, g.handler)
	ctx := context.Background()
	if _, _, _, err := s.AskExternal(ctx, desk, ExternalAsk{ExternalID: "q-1", Title: "T", Question: "Which one?", Options: []QuestionOption{{Label: "A"}, {Label: "B"}}}); err != nil {
		t.Fatalf("AskExternal: %v", err)
	}
	g.set(func() { g.down = true })
	if _, err := s.AnswerExternal(ctx, desk, "q-1", ExternalAnswer{Choice: 1}); err != nil {
		t.Fatalf("AnswerExternal during an outage: %v", err)
	}
	if p, _ := s.ExternalPending(ctx); len(p) != 0 {
		t.Fatalf("%d answer(s) offered for delivery before the graph holds them", len(p))
	}
	g.set(func() { g.down = false })
	drainAll(s)
	if p, _ := s.ExternalPending(ctx); len(p) != 1 {
		t.Fatalf("%d answer(s) offered after the drain; want 1", len(p))
	}
}

// A long transaction can meet every cut while the short canary gets through.
func TestALineThatDropsNeverDiscardsAWrite(t *testing.T) {
	g := &flakyGraph{}
	s, _, _ := arcadeOver(t, func(w http.ResponseWriter, r *http.Request) {
		if b, _ := io.ReadAll(r.Body); strings.Contains(string(b), "INSERT INTO Event") {
			panic(http.ErrAbortHandler)
		} else {
			r.Body = io.NopCloser(strings.NewReader(string(b)))
		}
		g.handler(w, r)
	})
	_, _ = addEvent(s, "kept")
	for range 3 * waitingStrikes {
		s.tryHead(context.Background())
	}
	if n, _, rej := s.Waiting(); n != 1 || rej != 0 {
		t.Fatalf("waiting %d, set aside %d; want the write kept", n, rej)
	}
}
