package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeAIM is an httptest ai-manager. It scripts the answer to each request id
// — how many 202s before the result, and the result's status and body — and
// counts the POSTs it receives per id, so a test can tell one turn from two.
// No binary is spawned and nothing spends money (M14.2).
type fakeAIM struct {
	mu       sync.Mutex
	posts    map[string]int
	known    map[string]bool // the request ids it accepted, or that a test seeded
	bodies   []ChatRequest
	auth     []string
	pending  int    // 202s before the result
	progress string // the body of those 202s; "" as an old ai-manager
	status   int    // result status; 0 = 200
	reply    string // result body
	submit   int    // POST status; 0 = 202
	down     bool
	provider string
	// loseSubmits and losePolls are how many POSTs are taken in, and how many
	// polls arrive, whose reply never reaches GAOS: the connection is cut, or
	// with proxy set, the proxy in front answers a page of its own.
	loseSubmits, losePolls int
	proxy                  bool
	missSubmits            int            // POSTs lost before ai-manager reads them
	takenAnyway            bool           // a submit refused with f.submit was accepted all the same
	failed                 map[string]int // the stored failure of one request
	lostAsks               int            // asks for a result lost, whatever the id
	onPost, onResult       func()         // run under the lock, when a turn is posted and after a result is given
	unauthorized           int            // polls answered 401 by the gateway itself
	// adminDown fails every admin call, the way an unreachable worker does.
	adminDown bool

	// The provisioning half: files per workspace, as the worker would keep
	// them, and how many writes reached it (TC-293 asserts zero).
	spaces map[string][]WorkspaceFile
	writes int

	// The answer route (M15): every answer it received, keyed by question id,
	// and the status it answers with (0 = 202).
	answers      map[string][]fakeAnswer
	answerStatus int

	// M16: the admin calls that named a vendor, "<vendor> <method> <path>",
	// and whether that vendor's pool fails them.
	vendorCalls []string
	agyDown     bool
	agySplit    bool // the pool's members hold different copies until a PUT
}

// lose drops this reply when *n says so.
func (f *fakeAIM) lose(w http.ResponseWriter, n *int) bool {
	if *n == 0 {
		return false
	}
	*n--
	if f.proxy {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte("<html>502 Bad Gateway</html>"))
		return true
	}
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		conn.Close()
	}
	return true
}

type fakeAnswer struct {
	RequestID string
	AnswerRequest
}

// endedGateway is the default client's transport until the test ends, and then
// knows no request: a turn a test left behind stops there, where a closed port
// would have it poll into the next tests' traffic records until its deadline.
type endedGateway struct {
	base  string
	ended atomic.Bool
}

func (e *endedGateway) RoundTrip(r *http.Request) (*http.Response, error) {
	if e.ended.Load() {
		return unknownRequest(r), nil
	}
	if tr := trafficWrap("ai-manager", e.base, nil); tr != nil {
		return tr.RoundTrip(r)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// seed makes the fake know a request, as if a process before this one had sent it.
func (f *fakeAIM) seed(ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		f.known[id] = true
	}
}

// knowsWhatItAccepted answers 404 for the result of a request h did not accept, as ai-manager does.
func knowsWhatItAccepted(h http.HandlerFunc) http.Handler {
	var accepted sync.Map
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/v1/requests/"), "/result"); ok {
			if _, known := accepted.Load(id); !known {
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, unknownRequestBody)
				return
			}
		}
		rec := httptest.NewRecorder()
		h(rec, r)
		if r.URL.Path == "/v1/chat" && rec.Code == http.StatusAccepted {
			accepted.Store(r.Header.Get("X-Request-ID"), true)
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	})
}

// unknownRequest is ai-manager's answer for an id it does not have.
func unknownRequest(r *http.Request) *http.Response {
	return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Request: r,
		Body: io.NopCloser(strings.NewReader(unknownRequestBody))}
}

const unknownRequestBody = `{"error":"unknown or expired request id"}`

func newFakeAIM(t *testing.T) (*fakeAIM, *AIMAdapter) {
	t.Helper()
	f := &fakeAIM{posts: map[string]int{}, known: map[string]bool{}, provider: "claude", spaces: map[string][]WorkspaceFile{},
		answers: map[string][]fakeAnswer{}}
	srv := httptest.NewServer(f)
	over := &endedGateway{base: srv.URL}
	t.Cleanup(func() { over.ended.Store(true); srv.Close() })
	// SendWithin is production's: a short one runs out when the test host stalls between a start and
	// its first call, and GAOS then rightly says nothing was sent. A test about that sets its own.
	ad := &AIMAdapter{
		Client: &AIMClient{Switch: switchedOnFlag(), Base: srv.URL, Creds: AIMCredentials{Login: "gaos", Secret: "chat-secret-MARKER", AdminKey: "admin-key-MARKER"},
			HTTP: &http.Client{Timeout: 30 * time.Second, Transport: over}},
		Model: "claude-sonnet-5", Provider: "anthropic", Tenant: "t1",
		PollEvery: time.Millisecond, Deadline: 5 * time.Second, SendWithin: 30 * time.Second, SettleFor: 20 * time.Millisecond,
	}
	return f, ad
}

func (f *fakeAIM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if f.unauthorized > 0 && strings.HasSuffix(r.URL.Path, "/result") {
		f.unauthorized--
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"unauthorized"}`)
		return
	}
	if f.down {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte(`{"error":"claude worker unreachable"}`))
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/chat":
		id := r.Header.Get("X-Request-ID")
		var body ChatRequest
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		f.bodies = append(f.bodies, body)
		f.posts[id]++
		if f.onPost != nil {
			f.onPost()
		}
		if f.lose(w, &f.missSubmits) {
			return
		}
		f.known[id] = f.known[id] || f.submit == 0 || f.takenAnyway
		if f.lose(w, &f.loseSubmits) {
			return
		}
		if f.submit != 0 {
			w.WriteHeader(f.submit)
			w.Write([]byte(`{"error":"scripted refusal"}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprintf(w, `{"request_id":%q,"status":"pending"}`, id)
	case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/questions/") && strings.HasSuffix(r.URL.Path, "/answer"):
		qid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/questions/"), "/answer")
		var a AnswerRequest
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &a)
		f.answers[qid] = append(f.answers[qid], fakeAnswer{RequestID: r.Header.Get("X-Request-ID"), AnswerRequest: a})
		f.known[r.Header.Get("X-Request-ID")] = f.answerStatus == 0
		if f.lose(w, &f.loseSubmits) {
			return
		}
		if f.answerStatus != 0 {
			w.WriteHeader(f.answerStatus)
			w.Write([]byte(`{"error":"scripted answer refusal"}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprintf(w, `{"request_id":%q,"question_id":%q,"status":"pending"}`, r.Header.Get("X-Request-ID"), qid)
	case strings.HasSuffix(r.URL.Path, "/result"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/requests/"), "/result")
		if f.lose(w, &f.lostAsks) {
			return
		}
		if !f.known[id] { // it never got a request of this id
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, unknownRequestBody)
			return
		}
		if f.lose(w, &f.losePolls) {
			return
		}
		if f.pending > 0 {
			f.pending--
			w.WriteHeader(http.StatusAccepted)
			io.WriteString(w, f.progress)
			return
		}
		if st := f.failed[id]; st != 0 {
			w.WriteHeader(st)
			io.WriteString(w, `{"error":"the provider failed"}`)
			return
		}
		if f.status != 0 {
			w.WriteHeader(f.status)
		}
		w.Write([]byte(f.reply))
		if f.onResult != nil {
			f.onResult()
		}
	case strings.HasPrefix(r.URL.Path, "/admin/"):
		f.serveAdmin(w, r)
	case r.URL.Path == "/v1/providers":
		fmt.Fprintf(w, `{"providers":[{"name":%q,"available":true},{"name":"minimax","available":true},`+
			`{"name":"antigravity","available":true,"default_model":"gemini-3.8-flash-high","models":["gemini-3.8-flash-high","gemini-3.8-flash-low","claude-sonnet-4-6"]}]}`, f.provider)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// gatewayCleared is a screened packet for task T-1, run R-1.
func gatewayCleared(t *testing.T) Cleared {
	t.Helper()
	p := Packet{TaskID: "T-1", RunID: "R-1", Role: "backend", DeskID: "p-5",
		Parts: []PacketPart{{Path: ".gaos/packet/task.md", Kind: KindTask, Body: "# T-1\nadd the thing"},
			{Path: ".gaos/packet/handoff.md", Kind: KindContract, Body: gatewayContract("T-1", "R-1", "backend")}}}
	c, _, err := Screen(EgressPolicy{}, Target{Provider: "anthropic"}, p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func handoffBlock(task, run string) string {
	return "```" + HandoffFence + "\n" + handoffExample(task, run, "backend") + "\n```"
}

func chatReply(text string, cost string, extra string) string {
	b, _ := json.Marshal(text)
	return fmt.Sprintf(`{"text":%s,"provider":"claude","model":"claude-sonnet-5","input_tokens":1200,"output_tokens":300,"cost_usd":%s,"session_id":"3f0c0000-0000-0000-0000-000000000001","workspace_id":"gaos-t1-p-5"%s}`, b, cost, extra)
}

func TestAGatewayTurnRecordsTheSessionTokensAndAMeasuredCost(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.reply = chatReply("did it\n\n"+handoffBlock("T-1", "R-1"), "0.42", "")
	att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if att.Outcome() != HandoffComplete || att.TokensIn != 1200 || att.TokensOut != 300 {
		t.Fatalf("attempt = %+v, want outcome complete with the reply's tokens", att)
	}
	if att.CostBasis != CostMeasured || att.CostUSD != 0.42 || att.Invocation != InvocationGateway {
		t.Fatalf("cost %v %q invocation %q, want 0.42 measured through the gateway (D-062)", att.CostUSD, att.CostBasis, att.Invocation)
	}
	if b := f.bodies[0]; !b.NewSession || b.WorkspaceID != "gaos-t1-p-5" || !strings.Contains(b.Prompt, "```"+HandoffFence) {
		t.Fatalf("the turn was sent as %+v; want a new session in the product's workspace with the reply contract", b)
	}
}

func TestA410OnResumeIsSessionLostAndOpensNoSessionInItsPlace(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.submit = http.StatusGone
	att, err := ad.turn(context.Background(), gatewayCleared(t), "3f0c0000-0000-0000-0000-000000000001")
	if err != nil || att.Failure != SigSessionLost || att.Outcome() != "failed" {
		t.Fatalf("a 410 gave %+v %v, want a failed attempt with %s (BR-40)", att, err, SigSessionLost)
	}
	for _, b := range f.bodies {
		if b.NewSession {
			t.Fatalf("a lost session was silently replaced by a new one: %+v", b)
		}
	}
}

func TestASessionWarningFailsTheTurnEvenWithAValidHandoff(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", `,"metadata":{"session_warning":"transcript not saved"}`)
	att, _ := ad.Dispatch(context.Background(), gatewayCleared(t))
	if att.Failure != SigTurnUnsaved || att.Outcome() != "failed" {
		t.Fatalf("a turn the gateway did not save gave %+v, want %s", att, SigTurnUnsaved)
	}
}

func TestA409IsBusyNotAFailedAttempt(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.submit = http.StatusConflict
	att, err := ad.turn(context.Background(), gatewayCleared(t), "3f0c0000-0000-0000-0000-000000000001")
	if !errors.Is(err, ErrTurnRunning) || att.Failure != "" || att.ExitClass != "" {
		t.Fatalf("a 409 gave %+v %v, want ErrTurnRunning and no attempt at all", att, err)
	}
}

func TestAResubmittedRequestIDStartsNoSecondTurn(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.pending = 3
	f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
	c := gatewayCleared(t)
	if _, err := ad.Dispatch(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if err := ad.Client.Submit(context.Background(), ad.RequestIDFor("R-1"), ChatRequest{Prompt: "again"}); err != nil {
		t.Fatal(err)
	}
	id := ad.RequestIDFor("R-1")
	if id != "gaos.t1.r-1" || f.posts[id] != 2 {
		t.Fatalf("request id %q posted %d times; the id must be deterministic so a resend is the same request", id, f.posts[id])
	}
	att, err := ad.Resume(context.Background(), c, RunRecord{Detail: map[string]string{"requestId": id}})
	if err != nil || att.Outcome() != HandoffComplete {
		t.Fatalf("polling the request id gave %+v %v, want the same completed attempt", att, err)
	}
}

func TestExtractHandoffTakesTheLastBlockAndKeepsTheProse(t *testing.T) {
	reply := "notes\n```go\nfmt.Println(1)\n```\n" + handoffBlock("T-1", "R-1")
	h, raw, err := ExtractHandoff(reply, "T-1", "R-1")
	if err != nil || h.Run != "R-1" || h.Status != HandoffComplete || !strings.Contains(raw, "task: T-1") {
		t.Fatalf("extract = %+v %q %v", h, raw, err)
	}
	bare := "```" + HandoffFence + "\ntask: T-1\nrun: R-1\nrole: qa\nstatus: blocked\ncriteria:\n  - id: AC-1   met: false   evidence: \"x\"\n```"
	if h, _, err := ExtractHandoff(bare, "T-1", "R-1"); err != nil || h.Status != HandoffBlocked {
		t.Fatalf("a block without --- lines: %+v %v", h, err)
	}
}

func TestARepliedHandoffForAnotherRunIsHandoffMissing(t *testing.T) {
	cases := map[string]string{
		"no block":         "I did the work but forgot the block.",
		"two runs":         handoffBlock("T-1", "R-0") + "\n" + handoffBlock("T-1", "R-1"),
		"the previous run": handoffBlock("T-1", "R-0"),
		"another task":     handoffBlock("T-9", "R-1"),
	}
	for name, reply := range cases {
		if _, _, err := ExtractHandoff(reply, "T-1", "R-1"); err == nil || !strings.HasPrefix(err.Error(), SigHandoffMissing) {
			t.Errorf("%s: err = %v, want %s", name, err, SigHandoffMissing)
		}
	}
}

func TestAGatewayCostThatIsMissingOrZeroIsUnavailable(t *testing.T) {
	zero, half := 0.0, 0.5
	cases := []struct {
		r    ChatReply
		want string
	}{
		{ChatReply{InputTokens: 10}, CostUnavailable},
		{ChatReply{CostUSD: &zero, OutputTokens: 900}, CostUnavailable},
		{ChatReply{CostUSD: &half, OutputTokens: 900}, CostMeasured},
	}
	for i, c := range cases {
		if usd, basis := gatewayCost(c.r); basis != c.want || (basis == CostUnavailable && usd != 0) {
			t.Errorf("case %d: %v %q, want %q and never a priced zero (BR-37)", i, usd, basis, c.want)
		}
	}
}

func TestTheGatewaySmokeRefusesAnUnreachableGatewayOrNoClaude(t *testing.T) {
	f, ad := newFakeAIM(t)
	if err := ad.Smoke(context.Background()); err != nil {
		t.Fatalf("smoke against a healthy gateway: %v", err)
	}
	f.provider = "minimax"
	if err := ad.Smoke(context.Background()); err == nil || !strings.Contains(err.Error(), "no available claude provider") {
		t.Fatalf("smoke with no claude provider: %v", err)
	}
	f.down = true
	if err := ad.Smoke(context.Background()); err == nil {
		t.Fatal("smoke passed against a gateway answering 502")
	}
}

func TestTheGatewayCredentialsNeverReachTheRecord(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
	att, _ := ad.Dispatch(context.Background(), gatewayCleared(t))
	f.down = true
	att2, err := ad.Dispatch(context.Background(), gatewayCleared(t))
	smoke := ad.Smoke(context.Background())
	evidence := fmt.Sprintf("%+v %+v %v %v", att, att2, err, smoke)
	for _, secret := range []string{"chat-secret-MARKER", "admin-key-MARKER"} {
		if strings.Contains(evidence, secret) {
			t.Fatalf("a credential reached the record: %s", evidence)
		}
	}
	for _, a := range f.auth {
		if strings.Contains(a, "admin-key-MARKER") {
			t.Fatal("the admin key was sent on a chat route; it is for provisioning only")
		}
	}
}

// serveAdmin answers the provisioning routes with the worker's manifest shape
// and its digest formula, so a sync against it proves the real arithmetic.
func (f *fakeAIM) serveAdmin(w http.ResponseWriter, r *http.Request) {
	if f.adminDown {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte(`{"error":"the worker is unreachable"}`))
		return
	}
	var body struct {
		ID    string          `json:"id"`
		Files []WorkspaceFile `json:"files"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/admin/workspaces/"), "/files")
	// M16: another vendor's copy is its own workspace on its own workers,
	// selected by ?provider=; Claude's is the unqualified id, as before.
	if v := r.URL.Query().Get("provider"); v != "" {
		f.vendorCalls = append(f.vendorCalls, v+" "+r.Method+" "+r.URL.Path)
		if f.agyDown {
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(`{"error":"at least one pool member is unreachable or failing"}`))
			return
		}
		if f.agySplit && r.Method == "GET" {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":"pool members disagree","members":{}}`))
			return
		}
		if r.Method == "PUT" {
			f.agySplit = false // one write reached every member
		}
		id, body.ID = vendorSpace(v, id), vendorSpace(v, body.ID)
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/admin/workspaces/provision":
		status := http.StatusOK
		if _, ok := f.spaces[body.ID]; !ok {
			f.spaces[body.ID], status = body.Files, http.StatusCreated
			f.writes++
		}
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"workspace":%s,"chat_listed_now":true,"active":true}`, f.manifest(body.ID))
	case f.spaces[id] == nil:
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"unknown workspace"}`))
	case r.Method == "PUT":
		f.spaces[id] = body.Files
		f.writes++
		w.Write([]byte(f.manifest(id)))
	default:
		w.Write([]byte(f.manifest(id)))
	}
}

// vendorSpace is the key the fake keeps vendor's copy of workspace id under.
func vendorSpace(vendor, id string) string { return vendor + "|" + id }

func (f *fakeAIM) manifest(id string) string {
	files := make([]BlueprintFile, len(f.spaces[id]))
	for i, wf := range f.spaces[id] {
		sum := sha256.Sum256([]byte(wf.Content))
		files[i] = BlueprintFile{Path: wf.Path, SHA256: hex.EncodeToString(sum[:])}
	}
	return fmt.Sprintf(`{"id":%q,"manifest_digest":%q,"files":[]}`, id, BlueprintDigest(files))
}

// saysProgress is ai-manager's 202 for a turn accepted at created and started at started (0 = not yet).
func saysProgress(status string, created, started int64) string {
	b := map[string]any{"request_id": "req-SECRET", "status": status, "created_at": time.Unix(created, 5e6).UTC().Format(time.RFC3339Nano)}
	if started > 0 {
		b["started_at"] = time.Unix(started, 5e6).UTC().Format(time.RFC3339Nano)
	}
	out, _ := json.Marshal(b)
	return string(out)
}

func TestAnUnfinishedReplySaysWhereTheTurnIs(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.seed("r-1")
	for name, c := range map[string]struct {
		body             string
		status           string
		created, started int64
	}{
		"pending":          {saysProgress("pending", 1700, 0), aimPending, 1700, 0},
		"processing":       {saysProgress("processing", 1700, 1703), aimProcessing, 1700, 1703},
		"empty":            {"", "", 0, 0},
		"not JSON":         {"<html>202</html>", "", 0, 0},
		"half JSON":        {`{"status":"processing","created_at":`, "", 0, 0},
		"wrong types":      {`{"status":7,"created_at":"2026-12-23T01:21:29Z"}`, "", 0, 0},
		"an unknown word":  {`{"status":"<b>resting</b>"}`, "", 0, 0},
		"times not a time": {`{"status":"processing","created_at":"yesterday","started_at":"0001-01-01T00:00:00Z"}`, aimProcessing, 0, 0},
	} {
		f.mu.Lock()
		f.pending, f.progress = 1, c.body
		f.mu.Unlock()
		before := time.Now().Unix()
		_, pr, done, err := ad.Client.poll(context.Background(), "r-1")
		if err != nil || done {
			t.Errorf("%s: poll said done=%v, err=%v; a 202 is a turn that runs, whatever its body", name, done, err)
		}
		if pr.Status != c.status || pr.CreatedAt != c.created || pr.StartedAt != c.started || pr.HeardAt < before {
			t.Errorf("%s: read %+v; want status %q, created %d, started %d, and when it was heard", name, pr, c.status, c.created, c.started)
		}
	}
}

func TestTheAdapterKeepsTheProgressOfItsTurns(t *testing.T) {
	kinds := map[string]func(t *testing.T, ad *AIMAdapter, c Cleared) error{
		"a normal turn": func(t *testing.T, ad *AIMAdapter, c Cleared) error {
			_, err := ad.Dispatch(context.Background(), c)
			return err
		},
		"a light turn": func(t *testing.T, ad *AIMAdapter, c Cleared) error {
			_, err := ad.lightTurn(context.Background(), ad.Client, c, "", "prompt", "ws")
			return err
		},
		"a repository turn": func(t *testing.T, ad *AIMAdapter, c Cleared) error {
			_, err := ad.repositoryTurn(context.Background(), ad.Client, c, "")
			return err
		},
	}
	for name, run := range kinds {
		for body, want := range map[string]string{saysProgress("processing", 1700, 1703): aimProcessing, "{broken": ""} {
			f, ad := newFakeAIM(t)
			f.pending, f.progress, f.reply = 2, body, chatReply("did it\n\n"+handoffBlock("T-1", "R-1"), "0.42", "")
			if err := run(t, ad, gatewayCleared(t)); err != nil {
				t.Errorf("%s with the 202 body %q ended with %v; its progress must not change its result", name, body, err)
			}
			if pr, step, ok := ad.Progress("R-1"); !ok || pr.Status != want || step != 0 {
				t.Errorf("%s with the 202 body %q left %+v, step %d, known %v; want %q on step 0", name, body, pr, step, ok, want)
			}
		}
	}

	// A turn of the process before this one, found on the second step of its chain.
	f, ad := newFakeAIM(t)
	base := ad.RequestIDFor("R-1")
	f.pending, f.progress, f.reply = 3, saysProgress("pending", 1700, 0), chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
	f.seed(base, stepRequestID(base, 1))
	ad.progress.put(base, TurnProgress{Status: aimProcessing, HeardAt: 1})
	if _, err := ad.Resume(context.Background(), gatewayCleared(t), RunRecord{RunID: "R-1", TaskID: "T-1", Attempt: 1,
		Detail: map[string]string{"requestId": base}}); err != nil {
		t.Fatal(err)
	}
	if pr, step, ok := ad.Progress("R-1"); !ok || step != 1 || pr.Status != aimPending {
		t.Fatalf("a resumed turn on its second provider left %+v, step %d, known %v; want pending on step 1, the highest one known", pr, step, ok)
	}

	// The memory is bounded, and the one heard longest ago goes first.
	var m turnProgress
	for i := 0; i <= maxTurnProgress; i++ {
		m.put(fmt.Sprintf("r-%d", i), TurnProgress{HeardAt: int64(1000 + i)})
	}
	_, first := m.m["r-0"]
	_, second := m.m["r-1"]
	if len(m.m) != maxTurnProgress || first || !second {
		t.Fatalf("after %d turns it remembers %d, the oldest among them: %v; want %d without the oldest", maxTurnProgress+1, len(m.m), first, maxTurnProgress)
	}
}
