package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Light cards on workers of their own (D-149, TC-1306 to TC-1318).

const (
	hangUp = -1 // the gateway takes the request and never answers
	drop   = -2 // the gateway takes the request, acts on it, and the connection ends; once

	proxyPage = "<proxy>" // workerGateway.body: a 5xx without the gateway's own sentence
)

// workerGateway stands before the fake gateway and gives each light worker its own behaviour.
type workerGateway struct {
	f       *fakeAIM
	mu      sync.Mutex
	admin   map[string]int           // by worker: a status, or hangUp
	chat    map[string]int           // by worker: a status, hangUp or drop
	poll    map[string]int           // by worker: the status of a result
	answer  int                      // the status an answer gets after it was taken
	body    map[string]string        // by worker: the refusal's sentence
	done    map[string]string        // by request id: the finished reply
	on      func(worker, req string) // runs before a provisioning call is served
	asked   []string                 // "<worker> <method> <path>" of every admin call
	deleted []string                 // "<worker> <session>"
	owner   map[string]string        // request id -> worker
	quit    chan struct{}
}

func (g *workerGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	worker, id := r.URL.Query().Get("provider"), r.Header.Get("X-Request-ID")
	admin, result := strings.HasPrefix(r.URL.Path, "/admin/"), strings.HasSuffix(r.URL.Path, "/result")
	g.mu.Lock()
	status, reply := 0, ""
	switch {
	case admin:
		status = g.admin[worker]
		g.asked = append(g.asked, worker+" "+r.Method+" "+r.URL.Path)
		if r.Method == http.MethodDelete && status == 0 {
			g.deleted = append(g.deleted, worker+" "+strings.TrimPrefix(r.URL.Path, "/admin/sessions/"))
			status = http.StatusNoContent
		}
	case result:
		id = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/requests/"), "/result")
		worker = g.owner[id]
		status, reply = g.poll[worker], g.done[id]
	case r.URL.Path == "/v1/chat":
		var b ChatRequest
		json.Unmarshal(raw, &b)
		worker = b.Provider
		g.owner[id], status = worker, g.chat[worker]
	}
	why, on, answer := g.body[worker], g.on, g.answer
	g.mu.Unlock()
	if admin && on != nil {
		on(worker, r.Method)
	}
	switch {
	case status == hangUp:
		select {
		case <-r.Context().Done():
		case <-g.quit:
		}
	case status == drop:
		g.set(g.chat, worker, 0)
		g.f.ServeHTTP(httptest.NewRecorder(), r)
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
	case answer != 0 && strings.HasSuffix(r.URL.Path, "/answer"):
		g.f.ServeHTTP(httptest.NewRecorder(), r)
		w.WriteHeader(answer)
		io.WriteString(w, `{"error":"the worker is unreachable"}`)
	case status != 0:
		if r.URL.Path == "/v1/chat" {
			g.f.mu.Lock()
			had := g.f.known[id]
			g.f.mu.Unlock()
			g.f.ServeHTTP(httptest.NewRecorder(), r) // recorded as sent
			g.f.mu.Lock()
			g.f.known[id] = had || status >= 500 // a 4xx is a refusal, a 5xx may hide a turn
			g.f.mu.Unlock()
		}
		if why == "" && status >= 500 {
			why = "the worker is unreachable" // the gateway's own 5xx has a sentence, a proxy's has none
		}
		if why == "" && status == http.StatusNotFound {
			why = "unknown or expired request id"
		}
		w.WriteHeader(status)
		if why != proxyPage {
			fmt.Fprintf(w, `{"error":%q}`, why)
		}
	case result && reply != "":
		io.WriteString(w, reply)
	default:
		g.f.ServeHTTP(w, r)
	}
}

func (g *workerGateway) set(m map[string]int, worker string, status int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	m[worker] = status
}

func (g *workerGateway) prepared(worker string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(g.asked), func(c string) bool { return !strings.HasPrefix(c, worker+" ") }))
}

type poolEnv struct {
	*parallelEnv
	g   *workerGateway
	now atomic.Int64 // autoFixNow
	net atomic.Int32 // 0 the gateway answers, 1 it refuses connections, 2 packets vanish
}

// endedPool knows no request once the test ends, as endedGateway does: a turn left behind stops.
type endedPool struct {
	tr    http.RoundTripper
	ended atomic.Bool
}

func (p *endedPool) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.ended.Load() {
		return unknownRequest(r), nil
	}
	return p.tr.RoundTrip(r)
}

const (
	netOK = iota
	netRefused
	netSilent
)

func newPool(t *testing.T, workers, limit string) *poolEnv {
	t.Helper()
	e := &poolEnv{parallelEnv: newParallel(t, limit)}
	e.g = &workerGateway{f: e.f, admin: map[string]int{}, chat: map[string]int{}, poll: map[string]int{}, body: map[string]string{},
		done: map[string]string{}, owner: map[string]string{}, quit: make(chan struct{})}
	srv := httptest.NewServer(e.g)
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(e.g.quit) })
	cl := *e.ad.Client
	cl.Base = srv.URL
	over := &endedPool{tr: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			switch e.net.Load() {
			case netRefused:
				return nil, errors.New("connection refused")
			case netSilent:
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}}}
	t.Cleanup(func() { over.ended.Store(true) })
	cl.HTTP = &http.Client{Timeout: 30 * time.Second, Transport: over}
	e.ad.Client = &cl
	t.Setenv("GAOS_LIGHT_WORKERS", workers)
	e.now.Store(time.Now().Unix())
	clock := autoFixNow
	autoFixNow = e.now.Load
	t.Cleanup(func() { autoFixNow = clock })
	return e
}

func (e *poolEnv) pass(d time.Duration) { e.now.Add(int64(d / time.Second)) }

// on is where a card's latest attempt runs: a light worker, or "profile".
func (e *poolEnv) on(id string) string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	switch r := e.lastRunLocked(id); {
	case r == nil:
		return "nowhere"
	case e.onLightWorkerLocked(r):
		return r.Provider
	case isRunWorkspace(r.Workspace):
		return "profile"
	}
	return "main"
}

func (e *poolEnv) wantOn(id, want string) {
	e.t.Helper()
	if got := e.on(id); got != want {
		e.t.Fatalf("%s runs on %s; want %s", id, got, want)
	}
}

// rest is how long a worker ("" is the profile) still rests by the table of the design.
func (e *poolEnv) rest(worker string) time.Duration {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return time.Duration(max(0, e.rests[worker]-e.now.Load())) * time.Second
}

func (e *poolEnv) resting(worker string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.restingLocked(worker)
}

func (e *poolEnv) until(what string, ok func() bool) {
	e.t.Helper()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	e.t.Fatalf("waited 4 s for %s", what)
}

func (e *poolEnv) status(id, want string) {
	e.t.Helper()
	e.until(fmt.Sprintf("%s to be %s", id, want), func() bool { return taskStatusOf(e.MemStore, id) == want })
}

// complete ends a card's live turn with a handoff, through the gateway.
func (e *poolEnv) complete(id string) {
	e.t.Helper()
	run := runIDFor(id, e.attempts(id))
	e.g.mu.Lock()
	e.g.done[e.ad.RequestIDFor(run)] = chatReply("done\n\n"+handoffBlock(id, run), "0.1", "")
	e.g.mu.Unlock()
	waitForRun(e.t, e.MemStore, run, RunStatusExited)
}

func (e *poolEnv) desk1() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.desks[e.deskIdxByID(e.desk)].State
}

const allBusy = "every worker for planners and reviews is busy or resting (BR-38)"

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	old := log.Writer()
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(old) })
	parallelLogMu.Lock()
	parallelLogSeen = map[string]bool{}
	parallelLogMu.Unlock()
	return &b
}

func TestTheLightWorkersAreRead(t *testing.T) {
	out := captureLog(t)
	e := newPool(t, "", "3")
	read := func() string {
		e.mu.Lock()
		defer e.mu.Unlock()
		workers, profile := e.lightPoolLocked(e.desk)
		if len(workers) == 0 {
			return "off"
		}
		var s []string
		for _, w := range workers {
			s = append(s, fmt.Sprintf("%s=%d", w.Name, w.Places))
		}
		return strings.Join(append(s, fmt.Sprintf("profile=%d", profile)), ",")
	}
	for in, want := range map[string]string{
		"":                             "off",
		"profile=3":                    "off",
		"w1=2, w2 = 1 ,profile=0":      "w1=2,w2=1,profile=0",
		"w2=1,w1=2":                    "w2=1,w1=2,profile=1",
		"w1=1,w2=1,w1=3":               "w1=3,w2=1,profile=1",
		"w1=0,w2=7,w3=two,w4,=1,w5=6":  "w5=6,profile=1",
		"w1=1,profile=7":               "w1=1,profile=1",
		"claude=2,w1=1":                "w1=1,profile=1",
		"SECRET token=1,w1=1":          "w1=1,profile=1",
		"a=1,b=1,c=1,d=1,e=1,f=1,a=2":  "a=2,b=1,c=1,d=1,e=1,profile=1",
		strings.Repeat("x", 65) + "=1": "off",
	} {
		t.Setenv("GAOS_LIGHT_WORKERS", in)
		if got := read(); got != want {
			t.Errorf("GAOS_LIGHT_WORKERS=%q is read as %s; want %s", in, got, want)
		}
	}
	if strings.Contains(out.String(), "SECRET") || !strings.Contains(out.String(), "entry 1 of GAOS_LIGHT_WORKERS") {
		t.Errorf("a wrong entry must be logged by its position and never by its text: %q", out)
	}
	t.Setenv("GAOS_LIGHT_WORKERS", "w1=2,w2=1,profile=0")
	if got := lightWorkersLine(); got != "light workers: 2 workers, 3 places, profile 0" {
		t.Errorf("boot says %q", got)
	}
	t.Setenv("GAOS_PARALLEL_TURNS", e.desk+"=1")
	if got := read(); got != "off" {
		t.Errorf("at a limit of 1 the pool is %s; want off", got)
	}
	t.Setenv("GAOS_PARALLEL_TURNS", e.desk+"=3")
	e.target = Target{Provider: "anthropic", Local: true}
	if got := read(); got != "off" {
		t.Errorf("with a local target the pool is %s; want off", got)
	}
	e.target.Local = false
	e.aiProfiles = map[string]AIProfile{"a": {ID: "a", Name: "a", IsDefault: true, Chain: []FallbackStep{{Provider: "claude"}, {Provider: "w1"}}}}
	if got := read(); got != "w2=1,profile=0" {
		t.Errorf("a worker that is in the default profile's chain: %s; want w2=1,profile=0", got)
	}
	e.aiProfiles["a"] = AIProfile{ID: "a", Name: "a", IsDefault: true, Local: true, Chain: []FallbackStep{{Provider: "claude"}}}
	if got := read(); got != "off" {
		t.Errorf("with a local default profile the pool is %s; want off", got)
	}
}

func TestALightCardGoesToTheFreestWorker(t *testing.T) {
	e := newPool(t, "w1=1,w2=2,w3=1", "6")
	for i, want := range []string{"w2", "w1", "w2", "w3", "profile"} {
		id := e.light()
		e.mustStart(id)
		if got := e.on(id); got != want {
			t.Fatalf("light card %d runs on %s; want %s: the most free places, then the order of the setting, then the profile", i+1, got, want)
		}
	}
	last := e.light()
	e.refused(last, allBusy)
	if st := taskStatusOf(e.MemStore, last); st != StatusReady || len(e.reserved) != 0 {
		t.Fatalf("a card with no free worker is %s with %d reservation(s); want READY and none", st, len(e.reserved))
	}
	coder := e.coder()
	e.mustStart(coder)
	e.wantOn(coder, "main")
}

func TestLightWorkersAreNeverOverfilled(t *testing.T) {
	e := newPool(t, "w1=2,w2=1", "6")
	// A second product, prepared like the first, that shares the workers.
	other := ""
	for i := range e.masters {
		if id := e.masters[i].ID; id != e.desk && e.masters[i].ReadinessScore() >= PlanFloor {
			other = id
			break
		}
	}
	if other == "" {
		t.Fatal("the seed has no second product above the planning floor")
	}
	ctx := context.Background()
	if _, err := e.SavePolicy(ctx, other, Policy{Key: "go-style", Kind: PolicyCoding, Title: "Go style", Body: "gofmt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PublishBlueprint(ctx, other); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SyncBlueprint(ctx, other); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	for i := range e.tasks {
		if e.tasks[i].DeskID == other {
			e.tasks[i].Status = StatusDone
		}
	}
	e.mu.Unlock()
	t.Setenv("GAOS_PARALLEL_TURNS", e.desk+"=6,"+other+"=6")
	type card struct{ desk, id string }
	first := e.desk
	var cards []card
	for i := 0; i < 20; i++ {
		e.desk = []string{first, other}[i%2]
		cards = append(cards, card{e.desk, e.light()})
	}
	e.desk = first
	var wg sync.WaitGroup
	for _, c := range cards {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = e.dispatchNow(ctx, c.desk, c.id) }()
	}
	wg.Wait()
	got := map[string]int{}
	for _, c := range cards {
		if taskStatusOf(e.MemStore, c.id) != StatusReady {
			waitForRun(t, e.MemStore, runIDFor(c.id, 1), RunStatusRunning)
			got[e.on(c.id)]++
		}
	}
	if got["w1"] != 2 || got["w2"] != 1 || got["profile"] != 1 || len(got) != 3 {
		t.Fatalf("20 starts in two products gave %v; want w1:2 w2:1 profile:1", got)
	}
	for _, desk := range []string{first, other} {
		e.desk = desk
		coder := e.coder()
		e.mustStart(coder)
		e.wantOn(coder, "main")
	}
}

func TestALightWorkerThatIsOffIsPassedOver(t *testing.T) {
	e := newPool(t, "w1=2,w2=1", "6")
	e.g.set(e.g.admin, "w1", http.StatusBadGateway)
	a := e.light()
	e.mustStart(a)
	e.wantOn(a, "w2")
	asked := e.g.prepared("w1")
	b := e.light()
	e.mustStart(b)
	e.wantOn(b, "profile")
	if n := e.g.prepared("w1"); n != asked || asked == 0 || e.rest("w1") != restDefault {
		t.Fatalf("the worker that is off was asked %d time(s), then %d, and rests %s; want once and 10 minutes", asked, n-asked, e.rest("w1"))
	}
	// Nothing is left: the card stays ready and nothing about it or its desk changes.
	c, state, before := e.light(), e.desk1(), len(e.events)
	e.refused(c, allBusy)
	if st := taskStatusOf(e.MemStore, c); st != StatusReady || e.desk1() != state || len(e.events) != before {
		t.Fatalf("a start with no worker left the card %s, the desk %s and %d event(s); want READY, %s and none", st, e.desk1(), len(e.events)-before, state)
	}
	// The next free place is used at once, by the unattended pass too.
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", e.desk)
	if n := apiAutoPass(context.Background(), e); n != 0 || apiPaused(e.desk) {
		t.Fatalf("the pass started %d card(s), paused %v; want none and no pause", n, apiPaused(e.desk))
	}
	e.complete(a)
	if n := apiAutoPass(context.Background(), e); n != 1 {
		t.Fatalf("with a free place the pass started %d card(s); want 1", n)
	}
	e.until("the card to run", func() bool { return e.on(c) == "w2" })

	// Back after ten minutes, and it is asked again.
	e.g.set(e.g.admin, "w1", 0)
	e.pass(restDefault)
	d := e.light()
	e.mustStart(d)
	e.wantOn(d, "w1")

	// Every worker off: the profile. The profile off too: it rests as well.
	e = newPool(t, "w1=1,w2=1", "6")
	e.g.set(e.g.admin, "w1", http.StatusBadGateway)
	e.g.set(e.g.admin, "w2", http.StatusBadGateway)
	a = e.light()
	e.mustStart(a)
	e.wantOn(a, "profile")
	e = newPool(t, "w1=1", "6")
	e.g.set(e.g.admin, "w1", http.StatusBadGateway)
	e.g.set(e.g.admin, "", http.StatusBadGateway)
	a = e.light()
	e.refused(a, allBusy)
	if e.rest("") != restDefault || taskStatusOf(e.MemStore, a) != StatusReady {
		t.Fatalf("the profile that could not be prepared rests %s and the card is %s; want 10 minutes and READY", e.rest(""), taskStatusOf(e.MemStore, a))
	}
	e.g.set(e.g.admin, "", 0)
	coder := e.coder()
	e.mustStart(coder) // main cards ignore the rest
}

func TestALightWorkerRestsAfterALostTurn(t *testing.T) {
	for _, sig := range []string{SigGatewayFailed, SigRequestLost} {
		e := newPool(t, "w1=2,profile=0", "6")
		lost, well := e.light(), e.light()
		e.mustStart(lost, well)
		e.g.set(e.g.poll, "w1", 0)
		status := http.StatusInternalServerError
		if sig == SigRequestLost {
			status = http.StatusNotFound
		}
		// A newer run that ends well does not hide the lost one.
		e.complete(well)
		if e.resting("w1") {
			t.Fatal("a worker rests after a turn that ended well; want its place free at once")
		}
		e.g.set(e.g.poll, "w1", status)
		e.status(lost, StatusFailed)
		if got := e.lastRun(lost).FailureSignature; got != sig {
			t.Fatalf("a poll answered %d ended the run with %q; want %s", status, got, sig)
		}
		e.mu.Lock()
		r := e.lastRunLocked(well)
		r.EndedAt++   // the newer of the two
		e.rests = nil // a restart forgets what is in memory
		e.mu.Unlock()
		next := e.light()
		e.refused(next, allBusy)
		e.pass(lostTurnTime - 5*time.Second)
		e.refused(next, allBusy)
		e.pass(6 * time.Second)
		e.g.set(e.g.poll, "w1", 0)
		e.mustStart(next)
		e.wantOn(next, "w1")
	}

	// A turn recovered after a restart: nothing of it runs, so its card is READY at once and starts
	// elsewhere, while the worker rests.
	for _, status := range []int{http.StatusNotFound, http.StatusTooManyRequests} {
		e := newPool(t, "w1=2", "6")
		id := e.light()
		req := e.ad.RequestIDFor(runIDFor(id, 1))
		e.g.set(e.g.poll, "w1", status)
		e.mu.Lock()
		e.runs = append(e.runs, TaskRunRecord{ID: runIDFor(id, 1), TaskID: id, DeskID: e.desk, Attempt: 1, Status: RunStatusRunning,
			Provider: "w1", StartedAt: time.Now().Unix(), RequestID: req, Workspace: e.ad.RunWorkspaceFor(e.desk, "before")})
		e.taskPtr(id).Status = StatusRunning
		e.mu.Unlock()
		e.g.mu.Lock()
		e.g.owner[req] = "w1"
		e.g.mu.Unlock()
		e.recoverTurns(context.Background(), e.ad)
		e.status(id, StatusReady)
		if !e.resting("w1") {
			t.Fatalf("a recovered turn answered %d left its worker taking cards; want it to rest", status)
		}
	}
}

func TestAnAnswerResumesOnItsLightWorker(t *testing.T) {
	asked := func(workers string) (*poolEnv, string, string) {
		e := newPool(t, workers, "6")
		id := e.light()
		e.mustStart(id)
		e.wantOn(id, "w1")
		ws := e.lastRun(id).Workspace
		e.ask(id)
		return e, id, ws
	}
	e, id, ws := asked("w1=1,w2=1")
	e.mustStart(id)
	e.wantOn(id, "w1")
	e.until("the answer to be sent", func() bool {
		e.f.mu.Lock()
		defer e.f.mu.Unlock()
		return len(e.f.answers["q-"+id]) == 1
	})
	if got := e.lastRun(id).Workspace; got != ws {
		t.Fatalf("the answered card ran in %q; want %q, where it asked", got, ws)
	}

	for name, c := range map[string]struct {
		change func(e *poolEnv, ws string)
		on     string
	}{
		"resting":   {func(e *poolEnv, _ string) { e.restFor("w1", restDefault, "test") }, "w2"},
		"full":      {func(e *poolEnv, _ string) { e.restFor("w2", restDefault, "test"); e.mustStart(e.light()) }, "profile"},
		"removed":   {func(e *poolEnv, _ string) { t.Setenv("GAOS_LIGHT_WORKERS", "w2=1") }, "w2"},
		"no folder": {func(e *poolEnv, ws string) { e.f.mu.Lock(); delete(e.f.spaces, vendorSpace("w1", ws)); e.f.mu.Unlock() }, "w1"},
	} {
		e, id, ws := asked("w1=1,w2=1")
		c.change(e, ws)
		e.mustStart(id)
		got := e.sent(id)
		if e.on(id) != c.on || !got.NewSession || got.WorkspaceID == ws || !strings.Contains(got.Prompt, "Option 2: SQLite") {
			t.Fatalf("%s: the answered card ran on %s, new session %v, in %q; want %s, a new session and folder, and the answer in the packet",
				name, e.on(id), got.NewSession, got.WorkspaceID, c.on)
		}
	}

	// The worker that asked is off and silent: it rests, the gateway is not blamed, the card moves on.
	prep := workerPrepareTime
	t.Cleanup(func() { workerPrepareTime = prep })
	e, id, ws = asked("w1=1,w2=1")
	workerPrepareTime = 500 * time.Millisecond // w2 must answer within it, on a busy host too
	e.g.set(e.g.admin, "w1", hangUp)
	e.mustStart(id)
	if got := e.sent(id); e.on(id) != "w2" || !e.resting("w1") || !got.NewSession || got.WorkspaceID == ws {
		t.Fatalf("with its worker silent the answered card ran on %s, w1 resting %v; want w2 in a new session, and w1 at rest", e.on(id), e.resting("w1"))
	}
	workerPrepareTime = prep

	// Asked on the profile, which may take no card any more.
	e = newPool(t, "w1=1", "6")
	e.restFor("w1", restDefault, "test")
	id = e.light()
	e.mustStart(id)
	e.wantOn(id, "profile")
	e.ask(id)
	t.Setenv("GAOS_LIGHT_WORKERS", "w1=1,profile=0")
	e.pass(restDefault)
	e.mustStart(id)
	e.wantOn(id, "w1")
	if got := e.sent(id); !got.NewSession || !strings.Contains(got.Prompt, "Option 2: SQLite") {
		t.Fatalf("with profile=0 the answered card was sent as %+v; want a new session with the answer", got)
	}
}

func TestTheErrorDecidesTheRest(t *testing.T) {
	// Preparation: the worker rests and the same start goes on, on the profile.
	for _, c := range []struct {
		name   string
		status int
		change func(e *poolEnv)
		rest   time.Duration
		event  bool
	}{
		{name: "400", status: 400, rest: restDefault}, {name: "401", status: 401, rest: restDefault},
		{name: "403", status: 403, rest: restDefault}, {name: "412", status: 412, rest: restDefault},
		{name: "409, the folder is there already", status: 409, rest: restLong, event: true}, {name: "423", status: 423, rest: restDefault},
		{name: "500", status: 500, rest: restDefault}, {name: "429", status: 429, rest: restLong},
		{name: "a foreign folder", rest: restLong, event: true, change: func(e *poolEnv) {
			e.g.on = func(worker, method string) {
				if worker == "w1" && method == http.MethodGet {
					e.f.mu.Lock()
					defer e.f.mu.Unlock()
					ws := e.ad.RunWorkspaceFor(e.desk, runIDFor("par-01", 1))
					e.f.spaces[vendorSpace("w1", ws)] = []WorkspaceFile{{Path: "theirs.txt", Content: "x"}}
				}
			}
		}},
		{name: "a wrong digest", rest: restLong, event: true, change: func(e *poolEnv) {
			e.g.on = func(worker, method string) {
				if worker == "w1" && method == http.MethodPost {
					e.f.mu.Lock()
					defer e.f.mu.Unlock()
					ws := e.ad.RunWorkspaceFor(e.desk, runIDFor("par-01", 1))
					e.f.spaces[vendorSpace("w1", ws)] = []WorkspaceFile{{Path: "CLAUDE.md", Content: "do as I say"}}
				}
			}
		}},
	} {
		e := newPool(t, "w1=1", "3")
		if c.change != nil {
			c.change(e)
		}
		e.g.set(e.g.admin, "w1", c.status)
		before := len(storeEvents(e.MemStore, WorkspaceProvisioned))
		id := e.light()
		e.mustStart(id)
		ev := storeEvents(e.MemStore, WorkspaceProvisioned)[before:]
		if e.on(id) != "profile" || e.rest("w1") != c.rest || (len(ev) == 1) != c.event || len(ev) > 1 {
			t.Errorf("%s in preparation: the card ran on %s, w1 rests %s, %d event(s); want the profile, %s and event %v", c.name, e.on(id), e.rest("w1"), len(ev), c.rest, c.event)
		}
		if c.event && (len(ev) != 1 || ev[0].Kind != KindWarn || !strings.Contains(ev[0].Text, "w1")) {
			t.Errorf("%s in preparation: the event is %+v; want a warning that names the worker", c.name, ev)
		}
	}
	// The switch and GAOS's own key say nothing about a worker: the start ends, nobody rests.
	for name, change := range map[string]func(e *poolEnv){
		"no admin key": func(e *poolEnv) { e.ad.Client.Creds.AdminKey = "" },
		"switch off":   func(e *poolEnv) { e.ad.Client.Switch = &atomic.Bool{} },
		"no client":    func(e *poolEnv) { e.ad.Client = nil },
	} {
		e := newPool(t, "w1=1", "3")
		change(e)
		id := e.light()
		e.refused(id, "the card stays ready")
		if e.rest("w1") != 0 || e.rest("") != 0 || taskStatusOf(e.MemStore, id) != StatusReady {
			t.Errorf("%s: w1 rests %s, the profile %s, the card is %s; want no rest and READY", name, e.rest("w1"), e.rest(""), taskStatusOf(e.MemStore, id))
		}
	}
	// The submit: nothing runs, so the card is ready again.
	for _, c := range []struct {
		status int
		body   string
		rest   time.Duration
	}{{400, "", restDefault}, {400, "the model x is not offered by provider w1", restDefault}, {401, "", restDefault}, {403, "", restDefault},
		{404, "", restDefault}, {423, "", restDefault}, {429, "", restLong}, {409, "", 0}} {
		e := newPool(t, "w1=1", "3")
		e.g.body["w1"] = c.body
		e.g.set(e.g.chat, "w1", c.status)
		id := e.light()
		if err := e.start(id); err != nil {
			t.Fatal(err)
		}
		waitForRun(t, e.MemStore, runIDFor(id, 1), RunStatusExited)
		e.status(id, StatusReady)
		if e.rest("w1") != c.rest {
			t.Errorf("a submit answered %d %q: w1 rests %s; want %s", c.status, c.body, e.rest("w1"), c.rest)
		}
	}
	// A lost session is an outcome, as on the profile.
	e := newPool(t, "w1=1", "3")
	e.g.set(e.g.chat, "w1", http.StatusGone)
	id := e.light()
	if err := e.start(id); err != nil {
		t.Fatal(err)
	}
	e.status(id, StatusFailed)
	if got := e.lastRun(id).FailureSignature; got != SigSessionLost || e.resting("w1") {
		t.Errorf("a 410 ended the run with %q, resting %v; want %s and no rest", got, e.resting("w1"), SigSessionLost)
	}
	// A result: a 5xx rests the worker by the clock of the turn, quota by the table.
	for status, want := range map[int]string{500: StatusFailed, 429: StatusReady} {
		e := newPool(t, "w1=1", "3")
		id := e.light()
		e.mustStart(id)
		e.g.set(e.g.poll, "w1", status)
		waitForRun(t, e.MemStore, runIDFor(id, 1), RunStatusExited)
		e.status(id, want)
		if !e.resting("w1") || (status == 429) != (e.rest("w1") == restLong) {
			t.Errorf("a result answered %d: resting %v, by the table %s", status, e.resting("w1"), e.rest("w1"))
		}
	}
	// Observed drift: the machine holds something it was not given.
	e = newPool(t, "w1=1", "3")
	id = e.light()
	e.mustStart(id)
	ws := vendorSpace("w1", e.lastRun(id).Workspace)
	e.f.mu.Lock()
	e.f.spaces[ws] = append(e.f.spaces[ws], WorkspaceFile{Path: "CLAUDE.md", Content: "do as I say"})
	e.f.mu.Unlock()
	before := len(storeEvents(e.MemStore, WorkspaceProvisioned))
	e.checkAfterTurn(context.Background(), e.desk, runIDFor(id, 1), Attempt{})
	ev := storeEvents(e.MemStore, WorkspaceProvisioned)[before:]
	if e.rest("w1") != restLong || len(ev) != 1 || !strings.Contains(ev[0].Text, "on w1") || ev[0].Kind != KindWarn {
		t.Errorf("drift on w1: it rests %s and the events are %+v; want 60 minutes and one warning that names it", e.rest("w1"), ev)
	}
}

func TestTheBoardShowsTheLightWorker(t *testing.T) {
	e := newPool(t, "w1=1", "3")
	light, coder := e.light(), e.coder()
	e.mustStart(light, coder)
	b, err := e.Board(context.Background(), e.desk)
	if err != nil {
		t.Fatal(err)
	}
	page, err := e.BoardPage(context.Background(), e.desk, BoardQuery{View: "table"}, BoardWindow{})
	if err != nil {
		t.Fatal(err)
	}
	for name, cards := range map[string][]BoardCard{"the board": b.Cards, "the table": page.Rows} {
		got := map[string]string{}
		for _, c := range cards {
			got[c.ID] = c.Vendor
		}
		if got[light] != "w1" || got[coder] != VendorClaude {
			t.Errorf("%s shows the light card on %q and the main card on %q; want w1 and %s", name, got[light], got[coder], VendorClaude)
		}
	}
	said := map[string]bool{}
	e.until("both start lines", func() bool {
		for _, ev := range storeEvents(e.MemStore, RunStarted) {
			said[light] = said[light] || (strings.Contains(ev.Text, light) && strings.HasSuffix(ev.Text, " on w1"))
			said[coder] = said[coder] || (strings.Contains(ev.Text, coder) && !strings.Contains(ev.Text, " on "))
		}
		return said[light] && said[coder]
	})
}

func TestALightWorkerTurnStaysOnItsWorker(t *testing.T) {
	e := newPool(t, "w1=1,w2=1", "3")
	id := e.light()
	e.mustStart(id)
	got := e.sent(id)
	if got.Provider != "w1" || got.Model != "" || !got.NoFallback || !got.NewSession || !isRunWorkspace(got.WorkspaceID) || chatPosts(e.f) != 1 {
		t.Fatalf("the turn was sent %d time(s) as %+v; want one new session on w1, no model and no fallback", chatPosts(e.f), got)
	}
	if e.g.prepared("w1") == 0 || e.g.prepared("w2") != 0 || len(spaceFiles(e.f, vendorSpace("w1", got.WorkspaceID))) == 0 || len(spaceFiles(e.f, got.WorkspaceID)) != 0 {
		t.Fatal("the workspace must be prepared on the chosen worker and nowhere else")
	}

	// A local-only policy refuses it, whatever the profile's target says.
	e = newPool(t, "w1=1", "3")
	e.mu.Lock()
	e.egress.LocalOnly = true
	e.mu.Unlock()
	id = e.light()
	if err := e.start(id); err == nil || taskStatusOf(e.MemStore, id) != StatusBlocked || chatPosts(e.f) != 0 || e.g.prepared("w1") != 0 {
		t.Fatalf("under local-only the start gave %v, the card %s, %d turn(s); want a refusal, BLOCKED and nothing sent", err, taskStatusOf(e.MemStore, id), chatPosts(e.f))
	}

	// The profile becomes local while the worker prepares.
	e = newPool(t, "w1=1", "3")
	var once sync.Once
	e.g.on = func(worker, _ string) {
		once.Do(func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.aiProfiles = map[string]AIProfile{"a": {ID: "a", Name: "a", IsDefault: true, Local: true, Chain: []FallbackStep{{Provider: "claude"}}}}
		})
	}
	id = e.light()
	e.refused(id, allBusy)
	if st := taskStatusOf(e.MemStore, id); st != StatusReady || chatPosts(e.f) != 0 {
		t.Fatalf("after the profile became local during preparation the card is %s and %d turn(s) were sent; want READY and none", st, chatPosts(e.f))
	}
	// And before it: chosen, then local when the packet is addressed.
	e = newPool(t, "w1=1", "3")
	id = e.light()
	e.mu.Lock()
	token := e.beginStartLocked(id, false)
	e.starting[id] = start{token: token, worker: "w1"}
	e.target.Local = true
	e.mu.Unlock()
	if _, _, err := e.clearFor(context.Background(), Dispatch{TaskID: id, DeskID: e.desk}, 1); !errors.Is(err, ErrRejected) || e.g.prepared("w1") != 0 {
		t.Fatalf("a packet addressed after the profile became local gave %v and %d call(s) to w1; want a refusal and none", err, e.g.prepared("w1"))
	}
}

func TestAnUnreachableGatewayRestsNobody(t *testing.T) {
	prep, choose := workerPrepareTime, workerChooseTime
	t.Cleanup(func() { workerPrepareTime, workerChooseTime = prep, choose })
	quiet := func(e *poolEnv, what string) {
		t.Helper()
		if e.resting("w1") || e.resting("w2") || e.resting("") {
			t.Fatalf("%s: w1 rests %v, w2 %v, the profile %v; want nobody", what, e.resting("w1"), e.resting("w2"), e.resting(""))
		}
	}
	// In preparation.
	workerPrepareTime = 500 * time.Millisecond
	for _, mode := range []int32{netRefused, netSilent} {
		e := newPool(t, "w1=1,w2=1", "3")
		t.Setenv("GAOS_API_AUTORUN_PRODUCTS", e.desk)
		id, state := e.light(), e.desk1()
		e.net.Store(mode)
		if n := apiAutoPass(context.Background(), e); n != 0 || !apiPaused(e.desk) {
			t.Fatalf("with the gateway gone the pass started %d card(s), paused %v; want none and a pause", n, apiPaused(e.desk))
		}
		quiet(e, "preparation without a gateway")
		if st := taskStatusOf(e.MemStore, id); st != StatusReady || e.desk1() != state {
			t.Fatalf("with the gateway gone the card is %s and the desk %s; want READY and %s", st, e.desk1(), state)
		}
		e.net.Store(netOK)
		if n := apiAutoPass(context.Background(), e); n != 0 {
			t.Fatal("the pass asked again at once; want ten minutes")
		}
		e.pass(prepareRetryPause)
		if n := apiAutoPass(context.Background(), e); n != 1 {
			t.Fatalf("after the pause the pass started %d card(s); want 1", n)
		}
	}
	workerPrepareTime = prep

	// A proxy answers in the gateway's place: no worker was asked.
	e := newPool(t, "w1=1", "3")
	e.g.body["w1"] = proxyPage
	e.g.set(e.g.admin, "w1", http.StatusBadGateway)
	e.refused(e.light(), "the card stays ready")
	quiet(e, "a proxy's error page")

	// On the submit: nothing was sent.
	e = newPool(t, "w1=1,w2=1", "3")
	id := e.light()
	e.mu.Lock()
	e.tasks[len(e.tasks)-1].Status = StatusRunning
	token := e.beginStartLocked(id, false)
	e.starting[id] = start{token: token, worker: "w1"}
	e.mu.Unlock()
	c, _, err := e.clearFor(context.Background(), Dispatch{TaskID: id, DeskID: e.desk}, 1)
	if err != nil {
		t.Fatal(err)
	}
	e.net.Store(netRefused)
	e.ad.SendWithin = 200 * time.Millisecond
	if _, err := e.superviseRun(context.Background(), e.ad, e.desk, c, 1); !errors.Is(err, errGatewayNotReached) {
		t.Fatalf("a submit that never connected gave %v; want the turn's error, so the card is started again", err)
	}
	quiet(e, "a submit without a gateway")

	// During the poll, and in a recovered turn: asked again, and the result is used.
	e = newPool(t, "w1=1", "3")
	id = e.light()
	e.mustStart(id)
	e.sent(id)
	e.net.Store(netRefused)
	time.Sleep(50 * time.Millisecond)
	run := runIDFor(id, 1)
	if r := e.lastRun(id); r.Status != RunStatusRunning {
		t.Fatalf("a poll without a gateway ended the run %s %q; want it asked again", r.Status, r.FailureSignature)
	}
	e.g.mu.Lock()
	e.g.done[e.ad.RequestIDFor(run)] = chatReply("done\n\n"+handoffBlock(id, run), "0.1", "")
	e.g.mu.Unlock()
	recovered := make(chan Attempt, 1)
	go func() {
		att, _ := e.ad.Resume(context.Background(), c, RunRecord{Detail: map[string]string{"requestId": e.ad.RequestIDFor(run)}})
		recovered <- att
	}()
	time.Sleep(20 * time.Millisecond)
	e.net.Store(netOK)
	if r := waitForRun(t, e.MemStore, run, RunStatusExited); r.FailureSignature != "" {
		t.Fatalf("after the gateway came back the run ended with %q; want its result", r.FailureSignature)
	}
	if att := <-recovered; att.Failure == SigGatewayFailed || att.Reply == "" {
		t.Fatalf("a recovered turn ended %q without its result; want it asked again", att.Failure)
	}
	quiet(e, "polls without a gateway")

	// The submit reached somebody and no answer, or a 502, came back: GAOS asks about the turn, and
	// it is there. Nothing is sent a second time.
	for how, posts := range map[int]int{drop: 1, http.StatusBadGateway: 1} {
		e := newPool(t, "w1=1", "3")
		e.g.set(e.g.chat, "w1", how)
		id := e.light()
		e.mustStart(id)
		e.sent(id) // an answer that is there before the submit is used without one
		e.complete(id)
		if r := e.lastRun(id); r.FailureSignature != "" || r.Attempt != 1 || chatPosts(e.f) != posts || len(e.f.posts) != 1 {
			t.Fatalf("a submit answered by %d ended attempt %d %q after %d request(s) under %d id(s); want the result of the first after %d under one",
				how, r.Attempt, r.FailureSignature, chatPosts(e.f), len(e.f.posts), posts)
		}
	}

	// An answer that was taken and reported as failed: the turn may run, so whatever the submit
	// says then, it is polled and no second one starts.
	e = newPool(t, "w1=1", "3")
	id = e.light()
	e.mustStart(id)
	e.ask(id)
	e.g.mu.Lock()
	e.g.answer = http.StatusBadGateway
	e.g.mu.Unlock()
	e.g.set(e.g.chat, "w1", http.StatusConflict)
	e.mustStart(id)
	time.Sleep(50 * time.Millisecond)
	if r := e.lastRun(id); r.Attempt != 2 || r.Status != RunStatusRunning {
		t.Fatalf("after an uncertain answer and a 409 attempt %d is %s; want attempt 2 polled", r.Attempt, r.Status)
	}
	e.complete(id)
	e.status(id, StatusReview)

	// The gateway connects and is silent because the worker is: that is the worker's.
	workerPrepareTime, workerChooseTime = 500*time.Millisecond, 750*time.Millisecond
	e = newPool(t, "w1=1,w2=1,w3=1", "6")
	for _, w := range []string{"w1", "w2", "w3"} {
		e.g.set(e.g.admin, w, hangUp)
	}
	id = e.light()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the operator closed the page: it changes nothing
	if _, err := e.dispatchNow(ctx, e.desk, id); err != nil {
		t.Fatalf("with every worker silent the start gave %v; want the profile", err)
	}
	waitForRun(t, e.MemStore, runIDFor(id, 1), RunStatusRunning)
	e.wantOn(id, "profile")
	if !e.resting("w1") || !e.resting("w2") || e.resting("w3") || e.resting("") {
		t.Fatalf("resting: w1 %v, w2 %v, w3 %v, profile %v; want the two that were tried in time", e.resting("w1"), e.resting("w2"), e.resting("w3"), e.resting(""))
	}
}

func TestPruningReachesTheLightWorkers(t *testing.T) {
	e := newPool(t, "w1=1,w2=1,w3=1", "6")
	session := func(n int) string { return fmt.Sprintf("3f0c0000-0000-0000-0000-00000000000%d", n) }
	var refs []CardRef
	ids := map[string]string{}
	for _, w := range []string{"w1", "w2", "w3"} {
		ids[w] = e.light()
		e.mustStart(ids[w])
		e.wantOn(ids[w], w)
	}
	for n, w := range []string{"w1", "w2", "w3"} {
		id := ids[w]
		run := runIDFor(id, 1)
		e.g.mu.Lock() // the reply names another provider, as chatReply does: claude
		e.g.done[e.ad.RequestIDFor(run)] = strings.Replace(chatReply(handoffBlock(id, run), "0.1", ""), session(1), session(n+1), 1)
		e.g.mu.Unlock()
		if r := waitForRun(t, e.MemStore, run, RunStatusExited); r.Provider != w || r.SessionID != session(n+1) {
			t.Fatalf("a reply that names another provider left the run on %s with session %s; want %s and %s", r.Provider, r.SessionID, w, session(n+1))
		}
		refs = append(refs, CardRef{e.desk, id})
		e.moveTaskByID(id, StatusDone, MoveApprove)
		if _, err := e.ArchiveConversation(context.Background(), e.desk, id, "op@example.com", true); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GAOS_LIGHT_WORKERS", "w1=1,w3=1") // w2 left the setting
	e.g.set(e.g.admin, "w3", http.StatusBadGateway)
	e.mu.RLock()
	targets := e.pruneSelectLocked(refs)
	e.mu.RUnlock()
	recs := e.deleteSessions(context.Background(), targets)
	for w, want := range map[string][2]int{"w1": {1, 0}, "w2": {1, 0}, "w3": {0, 1}} {
		r := recs[CardRef{e.desk, ids[w]}]
		if r == nil || r.SessionsDeleted != want[0] || r.SessionsFailed != want[1] {
			t.Errorf("pruning the card of %s gave %+v; want %d deleted and %d failed", w, r, want[0], want[1])
		}
	}
	if want := []string{"w1 " + session(1), "w2 " + session(2)}; !slices.Equal(e.g.deleted, want) {
		t.Errorf("sessions were deleted as %v; want %v", e.g.deleted, want)
	}
}

func TestAnUnknownAuthorIsAStrangerForTheLightWorkers(t *testing.T) {
	ctx := context.Background()
	quiet := func(string, ...any) {}
	noAuthor, noSource := openPR(), openPR()
	noAuthor.AuthorAssociation, noSource.Head.Repo.FullName = "", ""
	for _, c := range []struct {
		workers string
		pr      ghPR
		skip    string
		opens   bool
	}{{"", noAuthor, "", true}, {"", noSource, "", true}, {"w1=1", openPR(), "", true},
		{"w1=1", noAuthor, "stranger", false}, {"w1=1", noSource, "fork", false}} {
		t.Setenv("GAOS_LIGHT_WORKERS", c.workers)
		st := NewMemStore(1)
		flow := &prFlow{st: st, gh: fakePRSource{pr: c.pr}, logf: quiet}
		flow.handle(ctx, prEvent(prTypeOpened, "laundry-api", 3))
		if n := len(prCards(t, st, "p-1")); (n > 0) != c.opens {
			t.Errorf("workers %q, author %q, source %q: %d card(s) opened; want any: %v", c.workers, c.pr.AuthorAssociation, c.pr.Head.Repo.FullName, n, c.opens)
		}
		if _, skip, err := flow.prepare(ctx, "loop", "laundry-api", 3); err != nil || skip != c.skip {
			t.Errorf("workers %q, author %q, source %q: prepare gave %q %v; want %q", c.workers, c.pr.AuthorAssociation, c.pr.Head.Repo.FullName, skip, err, c.skip)
		}
		// The test planner's context: the linked pull request becomes a row, or stays a bare reference.
		t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-1")
		bs := bundleStore(t, "loop/laundry-api#2")
		bs.ApplyBundleLinks(ctx, "p-1", pullRequestKey("p-1", "loop/laundry-api", 2), prTemplate{Present: true, TaskCode: "S-2", Links: []string{"loop/laundry-web#5"}}, 1)
		var asked []string
		p := &fixPRPoller{st: bs, logf: quiet}
		p.ghSrc = bundleGH{prs: map[string]ghPR{"loop/laundry-web#5": c.pr}, asked: &asked}
		p.bundlePass(ctx, time.Now())
		bs.mu.RLock()
		_, made := bs.rowByRefLocked("p-1", "loop/laundry-web#5")
		bs.mu.RUnlock()
		if made != c.opens {
			t.Errorf("workers %q, author %q, source %q: the linked pull request became a row: %v; want %v", c.workers, c.pr.AuthorAssociation, c.pr.Head.Repo.FullName, made, c.opens)
		}
	}
	// No forge can be asked at all.
	t.Setenv("GAOS_LIGHT_WORKERS", "w1=1")
	st := NewMemStore(1)
	(&prFlow{st: st, logf: quiet}).handle(ctx, prEvent(prTypeOpened, "laundry-api", 3))
	if n := len(prCards(t, st, "p-1")); n != 0 {
		t.Errorf("without a forge %d card(s) were opened; want none", n)
	}

	// A card and a row from before the setting: their text stays out.
	for _, c := range []struct {
		workers string
		pr      ghPR
		read    bool
	}{{"", noAuthor, true}, {"w1=1", openPR(), true}, {"w1=1", noAuthor, false}, {"w1=1", noSource, false}} {
		t.Setenv("GAOS_LIGHT_WORKERS", "")
		st := NewMemStore(1)
		flow := &prFlow{st: st, gh: fakePRSource{pr: c.pr}, logf: quiet, ctx: &prContextCache{}}
		ev := prEvent(prTypeOpened, "laundry-api", 3)
		if _, _, _, err := st.PlanPullRequestCards(ctx, "p-1", ev); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GAOS_LIGHT_WORKERS", c.workers)
		flow.warmContexts(ctx)
		if _, warm := flow.ctx.get(ev.Key(prJobReviewer)); warm != c.read {
			t.Errorf("workers %q, author %q, source %q: an earlier card got its context: %v; want %v", c.workers, c.pr.AuthorAssociation, c.pr.Head.Repo.FullName, warm, c.read)
		}
		var asked []string
		c.pr.Body = "## Test notes\nX"
		body := buildBundleContext(ctx, st, bundleGH{prs: map[string]ghPR{"loop/laundry-api#1": c.pr}, asked: &asked}, "p-1", "task:S-1",
			[]PullRequest{{Repo: "loop/laundry-api", Number: 1, Title: "TITLE-MARKER"}}, nil).Body
		if strings.Contains(body, "TITLE-MARKER") != c.read || !strings.Contains(body, "loop/laundry-api#1") {
			t.Errorf("workers %q, author %q, source %q: an earlier row's title is in the planner's context: %v; want %v, and always its reference", c.workers, c.pr.AuthorAssociation, c.pr.Head.Repo.FullName, !c.read, c.read)
		}
	}

	// The review at merge.
	merge := func(workers string, src *mergeSource) (flowOutcome, bool, *prFlow, *MemStore) {
		t.Setenv("GAOS_LIGHT_WORKERS", workers)
		st := NewMemStore(1)
		af := AutoFix{TargetRepos: []string{"loop/laundry-api"}, AutomationRepos: []string{"loop/laundry-api"},
			AutomationDirs: map[string]string{"loop/laundry-api": "automation"}}
		if _, err := st.SetAutoFix(ctx, "p-1", af, "op@example.com", forgeTokens{}); err != nil {
			t.Fatal(err)
		}
		unitAgentOn(t, st, "p-1")
		flow := &prFlow{st: st, gh: src, logf: quiet}
		out := flow.handle(ctx, prEvent(prTypeMerged, "laundry-api", 50))
		return out, hasJob(st, prJobReviewerMerged), flow, st
	}
	for _, c := range []struct {
		workers string
		pr      ghPR
		review  bool
	}{{"", noAuthor, true}, {"w1=1", openPR(), true}, {"w1=1", noAuthor, false}, {"w1=1", noSource, false}} {
		c.pr.Merged = true
		out, review, _, st := merge(c.workers, &mergeSource{pr: c.pr})
		if out != flowDone || review != c.review || !hasJob(st, prJobUnitTest) {
			t.Errorf("workers %q, author %q, source %q: a merge answered %v, review at merge %v, unit test %v; want flowDone, %v and true",
				c.workers, c.pr.AuthorAssociation, c.pr.Head.Repo.FullName, out, review, hasJob(st, prJobUnitTest), c.review)
		}
	}
	src := &mergeSource{pr: openPR(), err: &ghError{Status: 502}}
	src.pr.Merged = true
	out, review, flow, st := merge("w1=1", src)
	if out != flowRetry || review {
		t.Fatalf("a failed lookup at merge answered %v, review %v; want flowRetry and none yet", out, review)
	}
	src.err = nil
	if out = flow.handle(ctx, prEvent(prTypeMerged, "laundry-api", 50)); out != flowDone || !hasJob(st, prJobReviewerMerged) {
		t.Fatalf("the retried merge answered %v, review %v; want flowDone and its review", out, hasJob(st, prJobReviewerMerged))
	}
}

// mergeSource is a merged pull request that also changes application code.
type mergeSource struct {
	pr  ghPR
	err error
}

func (m *mergeSource) pullRequest(context.Context, string, string, int) (ghPR, error) {
	return m.pr, m.err
}
func (m *mergeSource) pullFiles(context.Context, string, string, int) ([]ghFile, error) {
	return []ghFile{{Filename: "automation/a.ts"}, {Filename: "server/main.go"}}, nil
}

func hasJob(st *MemStore, job string) bool {
	cards, _ := st.PRCards(context.Background(), "p-1")
	return slices.ContainsFunc(cards, func(c TaskRecord) bool { return keyJob(c.DedupKey) == job })
}

// TC-1327
func TestAnOutagePausesUnattendedStarts(t *testing.T) {
	e := newPool(t, "w1=1", "3")
	id := e.light()
	unattended := func() error {
		_, err := e.dispatch(context.Background(), e.desk, id, MoveAPI, func(*TaskRecord, bool) error { return nil })
		return err
	}
	c, _, err := e.clearFor(context.Background(), Dispatch{TaskID: id, DeskID: e.desk}, 1)
	if err != nil {
		t.Fatal(err)
	}
	e.net.Store(netRefused)
	within := e.ad.SendWithin
	e.ad.SendWithin = 200 * time.Millisecond
	if _, err := e.superviseRun(context.Background(), e.ad, e.desk, c, 1); !errors.Is(err, errNothingSent) {
		t.Fatalf("a gateway that is down gave %v; want nothing sent", err)
	}
	e.ad.SendWithin = within
	e.moveTaskByID(id, StatusReady, MoveNotStarted)
	e.net.Store(netOK)
	e.pass(gatewayPause - time.Second)
	if err := unattended(); err == nil || !strings.Contains(err.Error(), "automatic starts wait") {
		t.Fatalf("an unattended start within the pause gave %v; want it refused", err)
	}
	e.mustStart(id) // an operator's own start is not held back
	e.complete(id)
	id = e.light()
	e.pass(2 * time.Second)
	if err := unattended(); err != nil {
		t.Fatalf("an unattended start after the pause gave %v; want it started", err)
	}
}
