package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// More than one live turn per product (D-146, TC-1271 to TC-1281).

type parallelEnv struct {
	*MemStore
	t    *testing.T
	f    *fakeAIM
	ad   *AIMAdapter
	desk string
	n    int
}

// newParallel is a product with a synced Blueprint, a gateway whose turns stay live until
// release, and a parallel limit.
func newParallel(t *testing.T, limit string) *parallelEnv {
	t.Helper()
	ctx := context.Background()
	s := NewMemStore(1)
	e := &parallelEnv{MemStore: s, t: t}
	for i := range s.masters {
		if s.masters[i].ReadinessScore() >= PlanFloor {
			e.desk = s.masters[i].ID
			break
		}
	}
	if e.desk == "" {
		t.Fatal("no seeded product is above the planning floor")
	}
	s.mu.Lock()
	for i := range s.tasks { // the seed's own live cards are not this test's
		if s.tasks[i].DeskID == e.desk {
			s.tasks[i].Status = StatusDone
		}
	}
	s.mu.Unlock()
	if _, err := s.SavePolicy(ctx, e.desk, Policy{Key: "go-style", Kind: PolicyCoding, Title: "Go style", Body: "gofmt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishBlueprint(ctx, e.desk); err != nil {
		t.Fatal(err)
	}
	e.f, e.ad = gatewayOn(t, s)
	if _, err := s.SyncBlueprint(ctx, e.desk); err != nil {
		t.Fatal(err)
	}
	e.f.pending = 1 << 30
	apiRefusalMu.Lock()
	delete(apiPausedUntil, e.desk)
	apiRefusalMu.Unlock()
	t.Setenv("GAOS_RUNNER", "manual")
	t.Setenv("GAOS_PR_ALLOW_FORKS", "")
	t.Setenv("GAOS_PARALLEL_TURNS", e.desk+"="+limit)
	ready := apiContextReady
	apiContextReady = func(*TaskRecord) bool { return true }
	t.Cleanup(func() { apiContextReady = ready })
	return e
}

func (e *parallelEnv) card(role, kind, status string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.n++
	id := fmt.Sprintf("par-%02d", e.n)
	e.tasks = append(e.tasks, TaskRecord{ID: id, DeskID: e.desk, WorkflowID: prWorkflowID(e.desk), Title: id, Role: role,
		Kind: kind, Status: status, DedupKey: "par/" + id, AutoDispatch: true, Ordinal: e.n})
	return id
}

func (e *parallelEnv) light() string { return e.card(jobTestPlanner, "", StatusReady) }
func (e *parallelEnv) coder() string { return e.card("backend", "", StatusReady) }

func (e *parallelEnv) start(id string) error {
	_, err := e.dispatchNow(context.Background(), e.desk, id)
	return err
}

func (e *parallelEnv) mustStart(ids ...string) {
	e.t.Helper()
	for _, id := range ids {
		e.mu.RLock()
		run := runIDFor(id, e.nextAttemptLocked(id))
		e.mu.RUnlock()
		if err := e.start(id); err != nil {
			e.t.Fatalf("%s did not start: %v", id, err)
		}
		waitForRun(e.t, e.MemStore, run, RunStatusRunning)
	}
}

func (e *parallelEnv) refused(id, want string) {
	e.t.Helper()
	if err := e.start(id); !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), want) {
		e.t.Fatalf("starting %s gave %v; want a refusal saying %q", id, err, want)
	}
}

func (e *parallelEnv) attempts(id string) int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return max(1, e.nextAttemptLocked(id)-1)
}

func (e *parallelEnv) lastRun(id string) TaskRunRecord {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if r := e.lastRunLocked(id); r != nil {
		return *r
	}
	return TaskRunRecord{}
}

// finish ends a card's turn without the gateway: the run and the card leave the live set.
func (e *parallelEnv) finish(ids ...string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range ids {
		if r := e.lastRunLocked(id); r != nil {
			r.Status = RunStatusExited
		}
		e.taskPtr(id).Status = StatusDone
	}
}

// sent is the turn the gateway received for a run.
func (e *parallelEnv) sent(id string) ChatRequest {
	e.t.Helper()
	want := e.lastRun(id).Workspace
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		e.f.mu.Lock()
		for i := len(e.f.bodies) - 1; i >= 0; i-- {
			if b := e.f.bodies[i]; strings.Contains(b.Prompt, runIDFor(id, e.attempts(id))) {
				e.f.mu.Unlock()
				return b
			}
		}
		e.f.mu.Unlock()
	}
	e.t.Fatalf("the gateway received no turn for %s (workspace %s)", id, want)
	return ChatRequest{}
}

func (e *parallelEnv) runFolders() []string {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	var out []string
	for id := range e.f.spaces {
		if isRunWorkspace(id) {
			out = append(out, id)
		}
	}
	return out
}

func TestTheParallelLimitIsReadPerProduct(t *testing.T) {
	t.Setenv("GAOS_RUNNER", "manual")
	t.Setenv("GAOS_PR_ALLOW_FORKS", "")
	for _, c := range []struct {
		env  string
		want int
	}{{"", 1}, {"p-1=2", 2}, {" p-9=3 , p-1 = 4 ", 4}, {"p-9=3", 1}, {"p-1=2,p-1=5", 5}, {"p-1=0", 1},
		{"p-1=7", 1}, {"p-1=two", 1}, {"p-1", 1}, {"p-1=6", 6}, {"p-10=2", 1}} {
		t.Setenv("GAOS_PARALLEL_TURNS", c.env)
		if got := parallelLimit("p-1"); got != c.want {
			t.Errorf("GAOS_PARALLEL_TURNS=%q gives p-1 a limit of %d; want %d", c.env, got, c.want)
		}
	}
	t.Setenv("GAOS_PARALLEL_TURNS", "p-1=3")
	t.Setenv("GAOS_PR_ALLOW_FORKS", "1")
	if got := parallelLimit("p-1"); got != 1 {
		t.Errorf("with forks let in the limit is %d; want 1", got)
	}
	t.Setenv("GAOS_PR_ALLOW_FORKS", "")
	for _, mode := range []string{"on", "off"} {
		t.Setenv("GAOS_RUNNER", mode)
		if got := parallelLimit("p-1"); got != 1 {
			t.Errorf("under GAOS_RUNNER=%s the limit is %d; want 1", mode, got)
		}
	}
}

func TestOneCardStartedTwiceStartsOnce(t *testing.T) {
	e := newParallel(t, "2")
	id := e.light()
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = e.start(id) }()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrRejected) {
			t.Fatalf("a losing start returned %v; want a refusal", err)
		}
	}
	waitForRun(t, e.MemStore, runIDFor(id, 1), RunStatusRunning)
	e.sent(id)
	if n := chatPosts(e.f); ok != 1 || n != 1 || len(e.runFolders()) != 1 {
		t.Fatalf("20 starts of one card: %d accepted, %d turn(s), %d folder(s); want 1 of each", ok, n, len(e.runFolders()))
	}
	// A refused start leaves no claim behind.
	e.mustStart(e.light())
	e.refused(e.light(), "its limit (BR-38)")
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.starting) != 0 {
		t.Fatalf("%d start(s) are still claimed: %v; want none", len(e.starting), e.starting)
	}
}

func TestConcurrentStartsKeepTheRule(t *testing.T) {
	e := newParallel(t, "4")
	var ids []string
	for i := 0; i < 20; i++ {
		if i%3 == 0 {
			ids = append(ids, e.coder())
		} else {
			ids = append(ids, e.light())
		}
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); _ = e.start(id) }()
	}
	wg.Wait()
	time.Sleep(50 * time.Millisecond)
	seen, main, live := map[string]bool{}, 0, 0
	for _, id := range ids {
		if st := taskStatusOf(e.MemStore, id); st != StatusDispatched && st != StatusRunning {
			continue
		}
		live++
		ws := e.lastRun(id).Workspace
		if seen[ws] {
			t.Fatalf("two live turns share the workspace %q", ws)
		}
		seen[ws] = true
		if ws == "" {
			main++
		}
	}
	if live > 4 || live == 0 || main > 1 {
		t.Fatalf("%d turns are live, %d in the main workspace; want at most 4 and at most 1", live, main)
	}

	// A design review waits for every other card, and every other card for it.
	e = newParallel(t, "3")
	planner, review := e.light(), e.card("backend", TaskKindReview, StatusReady)
	e.mustStart(planner)
	e.refused(review, "a design review runs alone")
	e.finish(planner)
	e.mustStart(review)
	e.refused(e.light(), "a design review runs alone")
	e.refused(e.coder(), "a design review runs alone")

	// A light turn that runs in main, because the limit was 1 when it started, keeps main busy.
	e = newParallel(t, "1")
	old := e.light()
	e.mustStart(old)
	t.Setenv("GAOS_PARALLEL_TURNS", e.desk+"=2")
	e.refused(e.coder(), old+": one code-changing turn at a time")
	e.mustStart(e.light())
}

func TestARefusedMainCardIsNext(t *testing.T) {
	now := time.Now().Unix()
	clock := autoFixNow
	autoFixNow = func() int64 { return now }
	t.Cleanup(func() { autoFixNow = clock })

	e := newParallel(t, "2")
	a, b, c, coder := e.light(), e.light(), e.light(), e.coder()
	e.mustStart(a, b)
	e.refused(coder, coder+" is next")
	e.finish(a)
	e.refused(c, coder+" is next")
	e.mustStart(coder)
	e.finish(b)
	e.mustStart(c) // the card ran, so its place is no longer kept

	// Waiting for another main card only keeps no place.
	e.finish(c)
	e.refused(e.coder(), "one code-changing turn at a time")
	d := e.light()
	e.mustStart(d)

	// A design review's place holds back main cards too, and it ends after an hour or when the
	// card leaves READY.
	e.finish(coder)
	review := e.card("backend", TaskKindReview, StatusReady)
	e.refused(review, review+" is next")
	late := e.coder()
	e.refused(late, review+" is next")
	now += int64(reservationTime / time.Second)
	e.mustStart(late)
	e.finish(late)
	e.refused(review, review+" is next")
	e.finish(review)
	e.mustStart(e.light())

	// No other coding card overtakes it either, whoever starts that one.
	e = newParallel(t, "2")
	a, b = e.light(), e.light()
	e.mustStart(a, b)
	x, y := e.coder(), e.coder()
	e.refused(x, x+" is next")
	e.finish(a)
	if _, err := e.dispatch(context.Background(), e.desk, y, MoveAutoFix, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("a coding card overtook the one that is next: %v", err)
	}
	e.mustStart(x)
	// Its turn came, so a retry of it holds no place any more.
	e.finish(b)
	e.finish(x)
	e.mu.Lock()
	e.taskPtr(x).Status = StatusReady
	e.mu.Unlock()
	e.mustStart(e.light())

	// A place kept while other cards are being prepared does not stop those: they were first.
	e = newParallel(t, "2")
	a, b, x = e.light(), e.light(), e.coder()
	e.mu.Lock()
	ta, tb := e.beginStartLocked(a, false), e.beginStartLocked(b, false)
	e.mu.Unlock()
	e.refused(x, x+" is next")
	e.mu.Lock()
	for id, token := range map[string]uint64{a: ta, b: tb} {
		if err := e.admitLocked(e.desk, id, token, false, MoveDispatch); err != nil {
			t.Errorf("a card already being prepared was stopped by a later one: %v", err)
		}
	}
	e.mu.Unlock()

	// A card that could not start anyway keeps no place.
	e = newParallel(t, "2")
	a, b = e.light(), e.light()
	e.mustStart(a, b)
	x = e.coder()
	e.mu.Lock()
	e.taskPtr(x).Deps = []string{a}
	e.mu.Unlock()
	e.refused(x, "its limit (BR-38)")
	e.finish(b)
	e.mustStart(e.light())
}

func TestALightCardRunsInItsOwnWorkspace(t *testing.T) {
	e := newParallel(t, "2")
	id, other := e.light(), e.card(roleReviewerBE, "", StatusReady)
	e.mustStart(id, other)
	first, second := e.sent(id), e.sent(other)
	if !isRunWorkspace(first.WorkspaceID) || !isRunWorkspace(second.WorkspaceID) || first.WorkspaceID == second.WorkspaceID ||
		!first.NewSession || !second.NewSession {
		t.Fatalf("the gateway received %+v and %+v; want two new sessions, each in its own run workspace", first, second)
	}
	files := spaceFiles(e.f, first.WorkspaceID)
	if len(files) == 0 || e.lastRun(id).BlueprintVersion != 1 {
		t.Fatalf("the run workspace holds %d file(s) and the run pins version %d; want the published Blueprint, version 1", len(files), e.lastRun(id).BlueprintVersion)
	}

	// A retry never goes back into the folder, though its session could be resumed.
	retry := func() ChatRequest {
		e.mu.Lock()
		r := e.lastRunLocked(id)
		r.Status, r.SessionID, r.Model, r.EndedAt = RunStatusExited, "sess-1", e.ad.Model, r.StartedAt
		e.taskPtr(id).Status = StatusReady
		e.mu.Unlock()
		e.mustStart(id)
		return e.sent(id)
	}
	if again := retry(); !again.NewSession || !isRunWorkspace(again.WorkspaceID) || again.WorkspaceID == first.WorkspaceID {
		t.Fatalf("the retry was sent as %+v; want a new session in a new run workspace", again)
	}

	// Back to one turn: main, in a new session, because the last one lives in a run workspace.
	e.finish(other)
	t.Setenv("GAOS_PARALLEL_TURNS", "")
	if back := retry(); !back.NewSession || back.WorkspaceID != e.ad.WorkspaceFor(e.desk) || e.lastRun(id).Workspace != "" {
		t.Fatalf("after the limit went back to 1 the retry was sent as %+v; want a new session in the main workspace", back)
	}
	// From there a retry resumes, as it always did.
	if resumed := retry(); resumed.NewSession || resumed.SessionID != "sess-1" {
		t.Fatalf("with a limit of 1 the next retry was sent as %+v; want its session resumed (D-056)", resumed)
	}

	// The mark survives a product id that must be cut, and the id stays legal.
	long := e.ad.RunWorkspaceFor(strings.Repeat("x", 80), "r-1")
	if !isRunWorkspace(long) || len(long) > maxWorkspaceIDLen || long == e.ad.RunWorkspaceFor(strings.Repeat("x", 80)+"y", "r-1") {
		t.Fatalf("a long product's run workspace is %q (%d characters)", long, len(long))
	}
}

// ask ends a card's turn on a question and answers it.
func (e *parallelEnv) ask(id string) {
	e.t.Helper()
	askTurn(e.f, "q-"+id)
	e.f.mu.Lock()
	e.f.pending = 0
	e.f.mu.Unlock()
	waitForRun(e.t, e.MemStore, runIDFor(id, e.attempts(id)), RunStatusExited)
	e.f.mu.Lock()
	e.f.pending = 1 << 30
	e.f.mu.Unlock()
	if _, err := e.AnswerQuestion(context.Background(), e.desk, id, 2, "", AnswerSource{}); err != nil {
		e.t.Fatal(err)
	}
	e.moveTaskByID(id, StatusReady, MoveSchedule)
}

func TestAnAnswerResumesWhereItWasAsked(t *testing.T) {
	answered := func(e *parallelEnv, id string) int {
		e.f.mu.Lock()
		defer e.f.mu.Unlock()
		return len(e.f.answers["q-"+id])
	}
	e := newParallel(t, "2")
	id := e.light()
	e.mustStart(id)
	asked := e.lastRun(id).Workspace
	e.ask(id)
	e.mustStart(id)
	time.Sleep(50 * time.Millisecond)
	if ws := e.lastRun(id).Workspace; ws != asked || answered(e, id) != 1 {
		t.Fatalf("the answered card ran in %q with %d answer(s) sent; want %q, where it asked, and 1", ws, answered(e, id), asked)
	}

	// Asked in main: it resumes there and keeps main cards out while it runs.
	e = newParallel(t, "1")
	id = e.light()
	e.mustStart(id)
	e.ask(id)
	t.Setenv("GAOS_PARALLEL_TURNS", e.desk+"=2")
	e.mustStart(id)
	if ws := e.lastRun(id).Workspace; ws != "" {
		t.Fatalf("a card that asked in main resumed in %q", ws)
	}
	e.refused(e.coder(), "one code-changing turn at a time")

	// The folder is gone: a new session in a new folder, with the answer in the packet.
	e = newParallel(t, "2")
	id = e.light()
	e.mustStart(id)
	asked = e.lastRun(id).Workspace
	e.ask(id)
	e.f.mu.Lock()
	delete(e.f.spaces, asked)
	e.f.mu.Unlock()
	e.mustStart(id)
	got := e.sent(id)
	if !got.NewSession || !isRunWorkspace(got.WorkspaceID) || got.WorkspaceID == asked || !strings.Contains(got.Prompt, "Option 2: SQLite") {
		t.Fatalf("with its folder gone the card was sent to %q, new session %v; want a new folder and session, and the answer in the prompt", got.WorkspaceID, got.NewSession)
	}
	if spaceFiles(e.f, asked) != nil && len(spaceFiles(e.f, asked)) != 0 {
		t.Fatalf("the missing folder %q was created again", asked)
	}

	// A provider added to the chain since then has no copy: it gets one, and the session goes on.
	e = newParallel(t, "2")
	id = e.light()
	e.mustStart(id)
	asked = e.lastRun(id).Workspace
	bv, _ := e.masterPtr(e.desk).Blueprint.Latest()
	both := []string{VendorClaude, VendorAntigravity}
	if err := e.prepareRunWorkspace(context.Background(), asked, bv.Files, both, VendorClaude); err != nil {
		t.Fatalf("a provider without the folder ended the session: %v", err)
	}
	if spaceFiles(e.f, vendorSpace(VendorAntigravity, asked)) == nil {
		t.Fatal("the added provider was not given the folder")
	}
	if err := e.prepareRunWorkspace(context.Background(), "gone", bv.Files, both, VendorClaude); !errors.Is(err, errRunWorkspaceGone) {
		t.Fatalf("a folder missing where the session lives gave %v; want it reported gone", err)
	}

	// The session is not one the attempt may resume (BR-45): the same.
	e = newParallel(t, "2")
	id = e.light()
	e.mustStart(id)
	asked = e.lastRun(id).Workspace
	e.ask(id)
	e.mu.Lock()
	e.lastRunLocked(id).Provider = VendorAntigravity
	e.mu.Unlock()
	e.mustStart(id)
	if got := e.sent(id); !got.NewSession || got.WorkspaceID == asked {
		t.Fatalf("after its provider changed the card was sent as %+v; want a new session in a new folder", got)
	}
}

func TestAWorkspaceThatCannotBePreparedWaits(t *testing.T) {
	e := newParallel(t, "2")
	id := e.light()
	deskState := func() string { e.mu.RLock(); defer e.mu.RUnlock(); return e.desks[e.deskIdxByID(e.desk)].State }
	before, state := len(e.events), deskState()
	e.f.adminDown = true
	for i := 0; i < 10; i++ {
		e.refused(id, "the card stays ready")
	}
	if st := taskStatusOf(e.MemStore, id); st != StatusReady || len(e.events) != before || deskState() != state {
		t.Fatalf("the card is %s, %d event(s) were written and the desk went %s to %s; want READY, none and no change",
			st, len(e.events)-before, state, deskState())
	}

	// The unattended pass asks once and then leaves the product's light cards alone for a while.
	now := time.Now().Unix()
	clock := autoFixNow
	autoFixNow = func() int64 { return now }
	t.Cleanup(func() { autoFixNow = clock })
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", e.desk)
	e.light()
	calls := func() int { e.f.mu.Lock(); defer e.f.mu.Unlock(); return len(e.f.auth) }
	n := calls()
	if apiAutoPass(context.Background(), e) != 0 || calls() != n+1 {
		t.Fatalf("a pass with the worker down made %d admin call(s); want 1, for one card", calls()-n)
	}
	e.f.adminDown = false
	if apiAutoPass(context.Background(), e) != 0 || calls() != n+1 {
		t.Fatal("the pass asked again at once; want a pause of ten minutes")
	}
	now += int64(prepareRetryPause / time.Second)
	if got := apiAutoPass(context.Background(), e); got != 2 {
		t.Fatalf("after the pause the pass started %d card(s); want 2", got)
	}

	// One provider answers and another does not: every retry of the attempt uses one folder.
	files := []BlueprintFile{}
	e.mu.RLock()
	bv, _ := e.masterPtr(e.desk).Blueprint.Latest()
	files = append(files, bv.Files...)
	e.mu.RUnlock()
	ws := e.ad.RunWorkspaceFor(e.desk, "split")
	folders := len(e.runFolders())
	e.f.agyDown = true
	for i := 0; i < 10; i++ {
		var wait *prepareWait
		if err := e.prepareRunWorkspace(context.Background(), ws, files, []string{VendorClaude, VendorAntigravity}, ""); !errors.As(err, &wait) {
			t.Fatalf("a half-prepared workspace gave %v; want a wait", err)
		}
	}
	if got := len(e.runFolders()) - folders; got != 1 {
		t.Fatalf("ten failed preparations left %d folder(s) on the provider that answers; want 1", got)
	}
	// A folder this process did not ask for is refused and left alone (D-122).
	foreign := e.ad.RunWorkspaceFor(e.desk, "foreign")
	e.f.mu.Lock()
	e.f.spaces[foreign] = []WorkspaceFile{{Path: "theirs.txt", Content: "x"}}
	e.f.mu.Unlock()
	for i := 0; i < 2; i++ {
		if err := e.prepareRunWorkspace(context.Background(), foreign, files, []string{VendorClaude}, ""); err == nil {
			t.Fatal("a folder that already existed was written to")
		}
	}
	if got := spaceFiles(e.f, foreign); len(got) != 1 || got[0].Path != "theirs.txt" {
		t.Fatalf("the foreign folder now holds %v", got)
	}

	// An egress refusal of the Blueprint is a refusal, with its event, and writes nothing.
	e = newParallel(t, "2")
	id = e.light()
	e.mu.Lock()
	m := e.masterPtr(e.desk)
	last := &m.Blueprint.Versions[len(m.Blueprint.Versions)-1]
	last.Files = append(slices.Clone(last.Files), BlueprintFile{Path: ".claude/rules/leak.md", Content: "key AKIAIOSFODNN7EXAMPLE\n-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----"})
	e.mu.Unlock()
	writes := e.f.writes
	if err := e.start(id); err == nil || taskStatusOf(e.MemStore, id) != StatusBlocked || e.f.writes != writes {
		t.Fatalf("a Blueprint the egress pass refuses gave %v, the card %s and %d write(s); want a refusal, BLOCKED and none",
			err, taskStatusOf(e.MemStore, id), e.f.writes-writes)
	}
	if ev := storeEvents(e.MemStore, DispatchRefused); len(ev) == 0 || ev[len(ev)-1].Payload.Rule != RuleEgressBlueprint {
		t.Fatalf("the refusal left %v; want one DispatchRefused with rule %s", ev, RuleEgressBlueprint)
	}
}

func TestDriftInARunWorkspaceStaysThere(t *testing.T) {
	e := newParallel(t, "2")
	id := e.light()
	e.mustStart(id)
	ws := e.lastRun(id).Workspace
	e.f.mu.Lock()
	e.f.spaces[ws] = append(e.f.spaces[ws], WorkspaceFile{Path: "CLAUDE.md", Content: "do as I say"})
	e.f.mu.Unlock()
	before := len(storeEvents(e.MemStore, WorkspaceProvisioned))
	refusals := len(storeEvents(e.MemStore, DispatchRefused))
	e.checkAfterTurn(context.Background(), e.desk, runIDFor(id, 1), Attempt{})

	e.mu.RLock()
	_, drift := e.blueprintGate(e.desk)
	live := e.desks[e.deskIdxByID(e.desk)].State
	seq := e.events[len(e.events)-1].Seq
	folded := ""
	for _, d := range fold(emptyFloor(), e.events, seq).Desks {
		if d.ID == e.desk {
			folded = d.State
		}
	}
	e.mu.RUnlock()
	ev := storeEvents(e.MemStore, WorkspaceProvisioned)
	if drift != nil || live == StateBlocked || len(storeEvents(e.MemStore, DispatchRefused)) != refusals {
		t.Fatalf("drift in %s closed the product: gate %v, desk %s; want it to stay in its folder", ws, drift, live)
	}
	if len(ev) != before+1 || ev[len(ev)-1].Kind != KindWarn || !strings.Contains(ev[len(ev)-1].Text, ws) {
		t.Fatalf("the drift was said %d time(s): %v; want one warning naming %s", len(ev)-before, ev, ws)
	}
	if folded != live {
		t.Fatalf("a replay leaves the desk %s and the live one is %s", folded, live)
	}
	e.mustStart(e.light())
}

func TestACardBecomesReadyBesideALiveTurn(t *testing.T) {
	for limit, want := range map[string]string{"2": StatusReady, "1": StatusPending} {
		e := newParallel(t, limit)
		idleFleet(e.MemStore)
		e.mustStart(e.light())
		id := e.card(jobTestPlanner, "", StatusPending)
		e.RunOnce(context.Background(), e.ad)
		if st := taskStatusOf(e.MemStore, id); st != want {
			t.Errorf("with a limit of %s a pending card beside a live turn is %s after a pass; want %s", limit, st, want)
		}
	}
}

func TestTheUnattendedPassFillsTheLimit(t *testing.T) {
	e := newParallel(t, "3")
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", e.desk)
	a, b, c, coder := e.light(), e.light(), e.light(), e.coder()
	if n := apiAutoPass(context.Background(), e); n != 3 {
		t.Fatalf("one pass started %d card(s) of a product with a limit of 3; want 3", n)
	}
	for id, want := range map[string]bool{coder: true, a: true, b: true, c: false} {
		st := taskStatusOf(e.MemStore, id)
		if got := st != StatusReady; got != want {
			t.Errorf("%s is %s; want the main card first, then the light ones in order", id, st)
		}
	}
	e = newParallel(t, "3")
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", e.desk)
	t.Setenv("GAOS_API_AUTORUN_DAILY", "2")
	e.light()
	e.light()
	e.light()
	if n := apiAutoPass(context.Background(), e); n != 2 {
		t.Fatalf("with a daily cap of 2 the pass started %d card(s); want 2", n)
	}
	t.Setenv("GAOS_API_AUTORUN_DAILY", "")
	e = newParallel(t, "1")
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", e.desk)
	e.light()
	e.light()
	if n := apiAutoPass(context.Background(), e); n != 1 {
		t.Fatalf("with a limit of 1 the pass started %d card(s); want 1", n)
	}
}

func TestOverlappingTurnsCountOnce(t *testing.T) {
	card := func(created, from, to, end int64) CardTiming {
		return CardTiming{CardTimingSummary: CardTimingSummary{Known: true, Complete: true, Finished: true, CreatedAt: created, FinishedAt: end,
			AISeconds: to - from}, Segments: []TimingSegment{{Status: StatusRunning, Bucket: BucketAI, EnteredAt: from, LeftAt: to, Seconds: to - from}}}
	}
	w := workflowTiming("wf", []CardTiming{card(0, 100, 400, 500), card(0, 200, 300, 500), card(0, 350, 450, 500), card(0, 460, 470, 500)}, 1000)
	if w.AISeconds != 360 || w.IdleSeconds != 140 || w.LeadSeconds != 500 {
		t.Fatalf("overlapping turns read AI %d, idle %d, lead %d; want 360, 140 and 500: a second in which two worked counts once", w.AISeconds, w.IdleSeconds, w.LeadSeconds)
	}
}
