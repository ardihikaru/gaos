package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// No card without a repository (norepo.go, D-167, docs/designs/automation-kind-and-repo-cards.md §3.2).

// TC-1479. The last half reads the source: a route that plans a workflow again must fail here.
func TestNoRouteMakesACardWithoutARepository(t *testing.T) {
	srv, st := newTestServer(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/ui/cw"}, {"POST", "/ui/cw/step/2"}, {"POST", "/workflows"},
	} {
		form := url.Values{"step": {"1"}, "product": {"p-1"}, "goal": {"Ship it"}, "stories": {"US-01"}}
		if w := do(t, srv, c.method, c.path, form, boCookies()...); w.Code != http.StatusNotFound {
			t.Errorf("%s %s answered %d, want 404: the wizard makes cards with no repository", c.method, c.path, w.Code)
		}
	}
	for _, p := range []string{"/", "/ui/bo", "/products/p-1?tab=brd", "/products/p-1?tab=stories", "/products/p-1?tab=timeline", "/products/p-1?tab=board"} {
		b := do(t, srv, "GET", p, nil, boCookies()...).Body.String()
		for _, gone := range []string{"ui/cw", "Create workflow", "New task", `hx-post="workflows"`, "cwModal"} {
			if strings.Contains(b, gone) {
				t.Errorf("%s still holds %q of the create-workflow wizard", p, gone)
			}
		}
	}
	// The empty board and the help name New repository task only where it is offered.
	empty := boardHX(t, srv, "GET", "/products/p-5?tab=board", nil).Body.String()
	if !strings.Contains(empty, "No cards yet. A pull request in a linked repository makes one.</p>") || strings.Contains(empty, "New repository task") {
		t.Error("the empty board does not say what makes a card, or names New repository task where it is not offered")
	}
	arc, ms, _ := arcadeOver(t, (&fakeGraph{}).handler)
	ms.mu.Lock()
	ms.masterPtr("p-5").Repos = []string{"o/r"}
	ms.mu.Unlock()
	srv.store, srv.repositoryIssues = arc, &repositoryIssueWriter{allowed: map[string]bool{"o/r": true}}
	offered := boardHX(t, srv, "GET", "/products/p-5?tab=board", nil).Body.String()
	if !strings.Contains(offered, "makes one, and so does New repository task.</p>") ||
		!strings.Contains(offered, `<button class="btn btn-primary" type="button" hx-get="products/p-5/board/repository-task"`) {
		t.Error("New repository task is not the board's primary button, or the empty board does not name it")
	}
	if n := len(st.tasks); n != 0 {
		t.Errorf("%d card(s) were made", n)
	}

	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source to read: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "store_arcade.go" { // the store's own delegation
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range []string{".CreateWorkflow(", ".PlanWorkflow("} {
			if strings.Contains(string(src), call) {
				t.Errorf("%s calls %s): its cards have no repository (D-167)", f, call)
			}
		}
	}
}

// TC-1480
func TestTheSeedAddsNoCard(t *testing.T) {
	srv, st := newTestServer(t)
	srv.api = newAPIConfig(tokAdmin, tokQA, tokOut, "")
	var product map[string]any
	readSeedFile(t, "product.json", &product)
	seedWith := func(name string, plan any) (seedOut, string) {
		t.Helper()
		product["name"], product["repo"] = name, "example-org/"+slug(name)
		delete(product, "plan")
		if plan != nil {
			product["plan"] = plan
		}
		raw, _ := json.Marshal(product)
		code, out, body := seedCall(t, srv, raw)
		if code != 200 {
			t.Fatalf("seed %s: %d %s", name, code, body)
		}
		return out, body
	}
	// An older seed file with a plan loads, and a file without one is as good.
	for name, plan := range map[string]any{"With Plan": map[string]string{"goal": "Automate the shop", "priority": "high"}, "No Plan": nil} {
		out, body := seedWith(name, plan)
		if out.Tasks != 0 || !strings.Contains(body, `"tasks":0`) || len(st.tasksSnapshot(out.ProductID)) != 0 {
			t.Errorf("seed %q added %d card(s); the seed names no repository to work in, so it adds none", name, out.Tasks)
		}
	}
	if n := countEventsOfType(st, TaskPlanned) + countEventsOfType(st, WorkflowCreated); n != 0 {
		t.Errorf("the seeds wrote %d planning event(s), want none", n)
	}
	// The cards a product already has stay and are counted, and so do their epics' links.
	out, _ := seedWith("With Plan", nil)
	ctx := context.Background()
	if _, err := st.CreateWorkflow(ctx, WorkflowDraft{ProductID: out.ProductID, Goal: "An older plan"},
		[]PlanTask{{ID: "t-1", Title: "Automate", Role: "architect", Kind: TaskKindDesign},
			{ID: "t-2", Title: "Review", Role: "qa", Kind: TaskKindReview, Deps: []string{"t-1"}},
			{ID: "t-3", Title: "Build", Role: "qa", Kind: TaskKindImplement, Deps: []string{"t-2"}}}); err != nil {
		t.Fatal(err)
	}
	m, _ := st.Master(ctx, out.ProductID)
	epic := m.Qa.Epics[0]
	epic.Task = firstTaskTitled(st, out.ProductID, "Automate")
	if _, _, err := st.QaImport(ctx, out.ProductID, QaImportIn{Epics: []QaEpic{epic}}); err != nil {
		t.Fatal(err)
	}
	if out, _ = seedWith("With Plan", nil); out.Tasks != 3 || out.Product != "adopted" {
		t.Errorf("a seed of a product with 3 cards answered %+v, want adopted and 3 tasks", out)
	}
	if m, _ = st.Master(ctx, out.ProductID); m.Qa.Epics[0].Task != epic.Task {
		t.Errorf("a re-run cut the epic's link to its card: %q, want %q", m.Qa.Epics[0].Task, epic.Task)
	}
	// A record below the planning floor is seeded: nothing is planned, and the score is answered.
	product["brd"], product["modules"], product["diagrams"], product["decisions"], product["policies"] = map[string]any{}, nil, nil, nil, nil
	for _, e := range product["epics"].([]any) {
		e.(map[string]any)["module"] = ""
	}
	if out, _ := seedWith("Thin", nil); out.Score >= PlanFloor || out.Band == "" || out.Epics == 0 {
		t.Errorf("a thin seed = %+v, want its epics and a score below %d", out, PlanFloor)
	}
}

type oldCard struct {
	name     string
	task     TaskRecord
	ran      bool
	canceled bool
}

// oldCards puts one card per case on p-1, each on its own workflow unless it names one, as a
// version before D-167 left them.
var oldCards = []oldCard{
	{"backlog", TaskRecord{Status: StatusPending}, false, true},
	{"ready", TaskRecord{Status: StatusReady}, false, true},
	{"deferred", TaskRecord{Status: StatusDeferred}, false, true},
	{"held by the design gate", TaskRecord{Status: StatusBlocked, BlockReason: ReasonDesignUnreviewed}, false, true},
	{"added by the QA catalog", TaskRecord{Status: StatusBlocked, BlockReason: ReasonQaEpicAdded}, false, true},
	{"refused by the egress pass", TaskRecord{Status: StatusBlocked, BlockReason: BlockEgress}, false, false},
	{"blocked by an expired question", TaskRecord{Status: StatusBlocked, BlockReason: "the question expired"}, false, false},
	{"blocked with no reason", TaskRecord{Status: StatusBlocked}, false, false},
	{"with a run", TaskRecord{Status: StatusReady}, true, false},
	{"with an attempt", TaskRecord{Status: StatusPending, Retry: 1}, false, false},
	{"with a repository", TaskRecord{Status: StatusPending, DedupKey: "acme/route-api#5:pr-reviewer"}, false, false},
	{"done", TaskRecord{Status: StatusDone}, false, false},
	{"failed", TaskRecord{Status: StatusFailed}, false, false},
	{"waiting beside a dispatched card", TaskRecord{Status: StatusPending, WorkflowID: "wf-dispatched"}, false, false},
	{"dispatched", TaskRecord{Status: StatusDispatched, WorkflowID: "wf-dispatched"}, false, false},
	{"waiting beside a running card", TaskRecord{Status: StatusPending, WorkflowID: "wf-running"}, false, false},
	{"running", TaskRecord{Status: StatusRunning, WorkflowID: "wf-running"}, false, false},
	{"waiting beside a question", TaskRecord{Status: StatusPending, WorkflowID: "wf-asks"}, false, false},
	{"asks", TaskRecord{Status: StatusAwaitingInput, WorkflowID: "wf-asks"}, false, false},
	{"waiting beside a review", TaskRecord{Status: StatusPending, WorkflowID: "wf-review"}, false, false},
	{"in review", TaskRecord{Status: StatusReview, WorkflowID: "wf-review"}, false, false},
	{"waiting beside a pull request in work", TaskRecord{Status: StatusPending, WorkflowID: "wf-busy"}, false, true},
	{"a pull request in work", TaskRecord{Status: StatusRunning, WorkflowID: "wf-busy", DedupKey: "acme/route-api#6:pr-reviewer"}, false, false},
}

// TC-1481
func TestTheStartCancelsTheOldCardsWithoutARepository(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	st.mu.Lock()
	want := map[string]string{}
	for i, c := range oldCards {
		c.task.ID, c.task.DeskID, c.task.Title, c.task.Role = "old-"+itoa(i), "p-1", c.name, "qa"
		if c.task.WorkflowID == "" {
			c.task.WorkflowID = "wf-old-" + itoa(i)
		}
		if want[c.task.ID] = c.task.Status; c.canceled {
			want[c.task.ID] = StatusCanceled
		}
		st.tasks = append(st.tasks, c.task)
		if c.ran {
			st.runs = append(st.runs, TaskRunRecord{ID: "run-1", TaskID: c.task.ID, DeskID: "p-1", Attempt: 1})
		}
	}
	// Every product of the store, not one.
	st.tasks = append(st.tasks, TaskRecord{ID: "old-p2", DeskID: "p-2", WorkflowID: "wf-old-p2", Title: "other product", Status: StatusPending})
	want["old-p2"] = StatusCanceled
	st.mu.Unlock()

	// A parked floor sweeps nothing.
	if _, err := st.Replay(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if left, res, err := st.CancelCardsWithoutRepo(ctx); err != nil || left != nil || !isZeroResult(res) {
		t.Errorf("a parked floor was swept: left %v, %d event(s), err %v", left, len(res.NewEvents), err)
	}
	if _, err := st.Replay(ctx, -1); err != nil {
		t.Fatal(err)
	}

	left, res, err := st.CancelCardsWithoutRepo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range st.tasks {
		if tk.Status != want[tk.ID] {
			t.Errorf("the card %q is %s, want %s", tk.Title, tk.Status, want[tk.ID])
		}
	}
	id := func(name string) string {
		return "old-" + itoa(slices.IndexFunc(oldCards, func(c oldCard) bool { return c.name == name }))
	}
	if whole := []string{"wf-asks (" + id("asks") + " AWAITING_INPUT)", "wf-dispatched (" + id("dispatched") + " DISPATCHED)",
		"wf-review (" + id("in review") + " REVIEW)", "wf-running (" + id("running") + " RUNNING)"}; !slices.Equal(left, whole) {
		t.Errorf("the workflows left whole are %v, want %v", left, whole)
	}
	if len(res.NewEvents) != 7 || res.Floor.Desks == nil {
		t.Errorf("the Result holds %d event(s) and a floor %v; want 7, and the floor, or ArcadeDB writes no card", len(res.NewEvents), res.Floor.Desks != nil)
	}
	for _, e := range res.NewEvents {
		if e.Type != TaskMoved || e.Payload.Rule != RuleNoRepository || e.Payload.To != StatusCanceled {
			t.Errorf("the event %s has rule %q to %q, want a TaskMoved with rule no-repository", e.Type, e.Payload.Rule, e.Payload.To)
		}
	}
	// A second start finds nothing: an empty Result, which writes nothing.
	again, res, err := st.CancelCardsWithoutRepo(ctx)
	if err != nil || !isZeroResult(res) || !slices.Equal(again, left) {
		t.Errorf("a second sweep changed something: %d event(s), left %v, err %v", len(res.NewEvents), again, err)
	}
}

// TC-1482
func TestTheSweepAndTheDeskSurviveARestart(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := context.Background()
	const tenant = "conf-norepo"
	boot := func() *ArcadeStore {
		t.Helper()
		s, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := newArcadeTestStore(t, arc, tenant).(*ArcadeStore)
	made := map[string]string{}
	for _, name := range []string{"Route Desk", "Old Desk"} {
		res, err := first.CreateProduct(ctx, ProductDraft{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		made[name] = res.Master.ID
	}
	if _, err := first.CreateWorkflow(ctx, WorkflowDraft{ProductID: "p-1", Goal: "An older plan of the wizard"}, []PlanTask{
		{ID: "t-1", Title: "Design", Role: "architect", Kind: TaskKindDesign},
		{ID: "t-2", Title: "Review", Role: "qa", Kind: TaskKindReview, Deps: []string{"t-1"}},
		{ID: "t-3", Title: "Build", Role: "backend", Kind: TaskKindImplement, Deps: []string{"t-2"}}}); err != nil {
		t.Fatal(err)
	}
	var edges []struct {
		N int `json:"n"`
	}
	if err := arc.Query(ctx, `SELECT count(*) AS n FROM (SELECT expand(out('HAS_WORKFLOW')) FROM Product WHERE id = :p AND tenantId = :t)`,
		map[string]any{"t": tenant, "p": made["Route Desk"]}, &edges); err != nil || len(edges) != 1 || edges[0].N != 1 {
		t.Errorf("the created product has the HAS_WORKFLOW edges %+v, err %v; want 1", edges, err)
	}
	// A product created before D-167 has no Workflow row.
	if err := arc.Command(ctx, "DELETE FROM Workflow WHERE tenantId = :t AND productId = :p", map[string]any{"t": tenant, "p": made["Old Desk"]}, nil); err != nil {
		t.Fatal(err)
	}

	second := boot()
	route := deskOf(t, second.proj, made["Route Desk"])
	if route == nil || route.State != StateIdle || !strings.HasPrefix(route.WorkflowID, "wf-") {
		t.Fatalf("the desk of a created product came back as %+v, want an idle one with a workflow id", route)
	}
	if d := deskOf(t, second.proj, made["Old Desk"]); d != nil {
		t.Fatalf("the test did not remove the old product's desk: %+v", d)
	}
	seatAndSweep(ctx, second)

	third := boot()
	old := deskOf(t, third.proj, made["Old Desk"])
	if old == nil || old.WorkflowID == "" || old.WorkflowID == route.WorkflowID {
		t.Errorf("the desk the start seated came back as %+v, want one with a workflow id of its own", old)
	}
	if !reflect.DeepEqual(deskIDs(second.proj), deskIDs(third.proj)) {
		t.Errorf("a restart moved the desks from %v to %v", deskIDs(second.proj), deskIDs(third.proj))
	}
	cards := third.proj.tasksSnapshot("p-1")
	if len(cards) != 3 {
		t.Fatalf("%d cards came back, want 3", len(cards))
	}
	for _, c := range cards {
		if c.Status != StatusCanceled {
			t.Errorf("the canceled card %q came back %s: the sweep did not reach the graph", c.Title, c.Status)
		}
	}
	events := len(third.proj.rawEvents())
	seatAndSweep(ctx, third)
	if n := len(third.proj.rawEvents()); n != events {
		t.Errorf("a start after the sweep wrote %d event(s), want none", n-events)
	}
	// A pull request plans a card on either desk, and it is stored.
	for i, name := range []string{"Route Desk", "Old Desk"} {
		pid, repo := made[name], "route-api-"+itoa(i)
		if _, err := third.SetRepoLinked(ctx, pid, "acme/"+repo, true, 0, nil, testEmail); err != nil {
			t.Fatal(err)
		}
		if planned, _, _, err := third.PlanPullRequestCards(ctx, pid, acmeEvent(repo)); err != nil || len(planned) == 0 {
			t.Errorf("%s: a pull request planned %v, err %v", name, planned, err)
		}
	}
	fourth := boot()
	for name, pid := range made {
		if len(prCards(t, fourth, pid)) == 0 {
			t.Errorf("%s: the pull request's card is gone after a restart", name)
		}
	}
}

func acmeEvent(repo string) PREvent {
	ev := prEvent(prTypeOpened, repo, 5)
	ev.Org = "acme"
	return ev
}

func deskOf(t *testing.T, s *MemStore, pid string) *Desk {
	t.Helper()
	for _, d := range s.liveDesks() {
		if d.ID == pid {
			return &d
		}
	}
	return nil
}

func deskIDs(s *MemStore) []string {
	var ids []string
	for _, d := range s.liveDesks() {
		ids = append(ids, d.ID)
	}
	return ids
}

// TC-1483
func TestACreatedProductHasADeskAndGetsCards(t *testing.T) {
	ctx := context.Background()
	fg := &fakeGraph{}
	arc, st, _ := arcadeOver(t, fg.handler)
	srv, _ := newTestServer(t)
	srv.store = arc
	fg.take()
	before := deskIDs(st)
	r := httptest.NewRequest("POST", "/products", strings.NewReader(url.Values{"name": {"Route Shop"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("HX-Request", "true")
	for _, c := range boCookies() {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	srv.routes().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /products answered %d", w.Code)
	}
	ms, _ := st.Masters(ctx)
	pid := ms[len(ms)-1].ID
	d := deskOf(t, st, pid)
	if d == nil || d.State != StateIdle || d.WorkflowID == "" || len(d.Agents) != 0 {
		t.Fatalf("the new product's desk is %+v, want an idle one with a workflow id", d)
	}
	if got := deskIDs(st); !slices.Equal(got, append(before, pid)) {
		t.Errorf("the desks are %v, want the new one last after %v", got, before)
	}
	// The Product vertex goes first: the desk's HAS_WORKFLOW edge needs both its ends.
	stream := strings.Join(fg.take(), "\n")
	if p, wf := strings.Index(stream, "UPDATE Product"), strings.Index(stream, "UPDATE Workflow"); p < 0 || wf < 0 || p > wf {
		t.Errorf("the graph took Product at %d and Workflow at %d, want both, Product first", p, wf)
	}

	// Every page of a product whose desk is idle and holds no card answers.
	for _, tab := range []string{"brd", "stories", "board", "timeline", "qa", "blueprint"} {
		if w := do(t, srv, "GET", "/products/"+pid+"?tab="+tab, nil, boCookies()...); w.Code != http.StatusOK {
			t.Errorf("tab %s of the new product answered %d", tab, w.Code)
		}
	}
	idx := st.deskIdxByID(pid)
	if w := do(t, srv, "GET", "/tasks/"+itoa(idx)+"/context", nil, boCookies()...); w.Code != http.StatusOK {
		t.Errorf("the context of the new desk answered %d", w.Code)
	}
	if f, _ := st.Snapshot(ctx); f.Stats.Spend != NewMemStore(1).stats().Spend {
		t.Errorf("an idle desk moved the spend to %v", f.Stats.Spend)
	}

	// A pull request plans cards, and so does New repository task.
	if _, err := arc.SetRepoLinked(ctx, pid, "acme/route-shop-api", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	planned, _, _, err := arc.PlanPullRequestCards(ctx, pid, acmeEvent("route-shop-api"))
	if err != nil || len(planned) == 0 {
		t.Errorf("a pull request of a created product planned %v, err %v; it needs a desk", planned, err)
	}
	st.mu.Lock()
	*st.masterPtr(pid) = func() Master { // ready enough to plan on
		m := st.masterPtr("p-1").Clone()
		m.ID, m.Repos = pid, []string{"acme/route-shop-api"}
		return m
	}()
	st.mu.Unlock()
	batch := repositoryTaskBatch{ID: strings.Repeat("cd", 16), Product: pid, Title: "Tests for the route", Created: time.Now().Unix(),
		Entries: []repositoryTaskEntry{{repositoryTaskTarget: repositoryTaskTarget{"acme/route-shop-api", "main"}, Card: "repo-task-9", State: "pending"}}}
	if _, err := arc.insertRepositoryBatch(ctx, batch, map[string]bool{"acme/route-shop-api": true}); err != nil {
		t.Errorf("a repository task of a created product was refused: %v", err)
	}

	// SeatDesks finds nothing to do, and seats a product made before D-167 in the restart's order.
	if res, err := st.SeatDesks(ctx); err != nil || !isZeroResult(res) {
		t.Errorf("SeatDesks changed a floor where every product has a desk: err %v", err)
	}
	st.mu.Lock()
	gone := st.deskIdxByID("p-3")
	st.desks = slices.Delete(st.desks, gone, gone+1)
	st.focusIdx = st.deskIdxByID("p-4")
	seq := st.workflowSeq
	st.mu.Unlock()
	res, err := st.SeatDesks(ctx)
	if err != nil || res.Floor.Desks == nil || len(res.NewEvents) != 0 {
		t.Errorf("SeatDesks answered a floor %v and %d event(s), err %v; want the floor, or ArcadeDB writes no desk", res.Floor.Desks != nil, len(res.NewEvents), err)
	}
	if got := deskIDs(st); !slices.Equal(got, append(before, pid)) || st.desks[st.focusIdx].ID != "p-4" {
		t.Errorf("the desks are %v with the focus on %s, want %v and p-4", got, st.desks[st.focusIdx].ID, append(before, pid))
	}
	if d := deskOf(t, st, "p-3"); d.WorkflowID != "wf-"+itoa(seq+1) {
		t.Errorf("the seated desk has workflow %q, want wf-%d", d.WorkflowID, seq+1)
	}
}

// TC-1484
func TestAPolicyCardShowsThePolicyRepository(t *testing.T) {
	st := repoStore(t, "acme/route-tests")
	id := addCard(t, st, policyCardKey("portal", "GO-001:3"), "planner")
	t.Setenv("GAOS_POLICY_SYNC_GITHUB_REPO", "")
	for _, c := range []struct{ env, name, state, source string }{
		{"be=acme/route-policies,fe=acme/route-web-policies", "acme/route-policies", "unlinked", "policy"},
		{"be=acme/Route-API", "acme/route-api", "linked", "policy"},
		{"fe=acme/route-web-policies", "", "none", ""},
		{"", "", "none", ""},
	} {
		t.Setenv("GAOS_POLICY_REPOS", c.env)
		if got := repoOfCard(t, st, id); got.Name != c.name || got.State != c.state || got.Source != c.source || got.About != "" {
			t.Errorf("GAOS_POLICY_REPOS=%q: the policy card shows %+v, want %q, %s, source %q", c.env, got, c.name, c.state, c.source)
		}
	}
}
