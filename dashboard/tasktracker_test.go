package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// A task tracker behind GAOS's contract (D-104, D-118): the codec, the client, the profiles, the
// breaker and the people directory. TC-839 to TC-843, TC-1004 to TC-1008.

// ---------------------------------------------------------------- a fake tracker

// fakeTracker is the task-tracker contract as far as GAOS calls it, over h2c on loopback.
type fakeTracker struct {
	mu       sync.Mutex
	paths    []string
	headers  []http.Header
	users    []trPerson
	tasks    map[string]trTaskRow
	comments []string // "code|text"
	force    string   // a grpc-status every call answers, trailers-only
	forceMsg string
	mode     string // "", "trailers-only-ok", "big", "two-frames", "slow", "no-task"
	fail     error  // a page of ListPeople answers 14 when set
	// D-132: RecordMerge. merges records each request; merge answers it (nil: RECORDED); mergeHTTP
	// answers a bare HTTP status instead; mergeForce a grpc-status.
	merges     []trMergeReq
	merge      func(trMergeReq) trMergeAnswer
	mergeHTTP  int
	mergeForce string
}

// trMergeReq is one RecordMerge as the fake received it.
type trMergeReq struct {
	Code, Product, PRURL, Person, Nonce string
	DevDone                             bool
}

func (f *fakeTracker) mergeCalls() []trMergeReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]trMergeReq(nil), f.merges...)
}

func (f *fakeTracker) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.paths)
}

func (f *fakeTracker) set(fn func(f *fakeTracker)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func encPerson(p trPerson) []byte {
	var w pbWriter
	w.str(fPersonID, p.ID)
	w.str(fPersonUsername, p.Username)
	w.str(fPersonDisplayName, p.Name)
	w.str(fPersonRole, p.Role)
	w.str(fPersonGitHubLogin, p.GitHub)
	w.boolean(fPersonGitHubVerified, p.Checked)
	w.str(fPersonWhatsApp, p.WhatsApp)
	w.boolean(fPersonWhatsAppActive, p.WAActive)
	w.str(99, "a field GAOS does not know")
	return w.b
}

func encTask(t trTaskRow) []byte {
	var w pbWriter
	w.str(fTaskCode, t.Code)
	w.str(fTaskProductCode, t.ProductCode)
	w.uvarint(fTaskState, uint64(t.State))
	w.str(fTaskQAPersonID, t.QAID)
	if t.URL != "" {
		w.str(fTaskURL, t.URL)
	}
	if t.Title != "" {
		w.str(fTaskTitle, t.Title)
	}
	for _, a := range t.Assignees {
		w.str(fTaskAssignees, a)
	}
	return w.b
}

func grpcFrame(msg []byte) []byte {
	b := make([]byte, 5, 5+len(msg))
	binary.BigEndian.PutUint32(b[1:], uint32(len(msg)))
	return append(b, msg...)
}

func writeGRPC(w http.ResponseWriter, msg []byte, frames int) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
	w.WriteHeader(http.StatusOK)
	for i := 0; i < frames; i++ {
		_, _ = w.Write(grpcFrame(msg))
	}
	w.Header().Set("Grpc-Status", "0")
}

func writeGRPCStatus(w http.ResponseWriter, code, msg string) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Grpc-Status", code)
	w.Header().Set("Grpc-Message", msg)
	w.WriteHeader(http.StatusOK)
}

func (f *fakeTracker) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	f.headers = append(f.headers, r.Header.Clone())
	force, fmsg, mode, fail := f.force, f.forceMsg, f.mode, f.fail
	f.mu.Unlock()
	if mode == "slow" {
		time.Sleep(300 * time.Millisecond)
	}
	if r.URL.Path == trPathRecordMerge {
		f.mu.Lock()
		mh, mf := f.mergeHTTP, f.mergeForce
		f.mu.Unlock()
		if mh != 0 {
			w.WriteHeader(mh)
			return
		}
		if mf != "" {
			writeGRPCStatus(w, mf, "merge refused")
			return
		}
	}
	if force != "" {
		writeGRPCStatus(w, force, fmsg)
		return
	}
	if len(body) < 5 {
		writeGRPCStatus(w, "3", "no frame")
		return
	}
	req, err := pbParse(body[5:])
	if err != nil {
		writeGRPCStatus(w, "3", "bad message")
		return
	}
	var out pbWriter
	switch r.URL.Path {
	case trPathListPeople:
		if fail != nil {
			writeGRPCStatus(w, "14", "down")
			return
		}
		page, size := int(req.uint(fListPeopleReqPage)), int(req.uint(fListPeopleReqPageSize))
		f.mu.Lock()
		users := append([]trPerson(nil), f.users...)
		f.mu.Unlock()
		for i := (page - 1) * size; i < len(users) && i < page*size; i++ {
			out.bytes(fListPeopleRespPeople, encPerson(users[i]))
		}
		out.uvarint(fListPeopleRespTotal, uint64(len(users)))
	case trPathGetTask:
		f.mu.Lock()
		t, ok := f.tasks[req.str(fGetTaskReqCode)]
		f.mu.Unlock()
		if !ok {
			writeGRPCStatus(w, "5", "task not found")
			return
		}
		if mode != "no-task" {
			out.bytes(fGetTaskRespTask, encTask(t))
		}
	case trPathAddComment:
		f.mu.Lock()
		f.comments = append(f.comments, req.str(fAddCommentReqCode)+"|"+req.str(fAddCommentReqText))
		f.mu.Unlock()
	case trPathRecordMerge:
		mr := trMergeReq{Code: req.str(fRecordMergeReqCode), Product: req.str(fRecordMergeReqProduct),
			PRURL: req.str(fRecordMergeReqPRURL), Person: req.str(fRecordMergeReqPerson),
			DevDone: req.boolean(fRecordMergeReqDevDone), Nonce: req.str(fRecordMergeReqNonce)}
		f.mu.Lock()
		f.merges = append(f.merges, mr)
		fn := f.merge
		t := f.tasks[mr.Code]
		f.mu.Unlock()
		a := trMergeAnswer{Outcome: mergeOutcomeRecorded, Task: t}
		if fn != nil {
			a = fn(mr)
		}
		if a.Outcome != 0 {
			out.uvarint(fRecordMergeRespOutcome, uint64(a.Outcome))
		}
		out.bytes(fRecordMergeRespTask, encTask(a.Task))
		if a.Reason != "" {
			out.str(fRecordMergeRespReason, a.Reason)
		}
		if a.Label != "" {
			out.str(fRecordMergeRespLabel, a.Label)
		}
		if a.Nonce != "" {
			out.str(fRecordMergeRespNonce, a.Nonce)
		}
	default:
		writeGRPCStatus(w, "12", "unimplemented")
		return
	}
	switch mode {
	case "big":
		writeGRPC(w, bytes.Repeat([]byte{0}, 2<<20), 1)
	case "two-frames":
		writeGRPC(w, out.b, 2)
	case "trailers-only-ok":
		writeGRPCStatus(w, "0", "")
	default:
		writeGRPC(w, out.b, 1)
	}
}

// startFakeTracker serves f over h2c on a loopback port.
func startFakeTracker(t *testing.T, f *fakeTracker) string {
	t.Helper()
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	srv := &http.Server{Protocols: &p, Handler: http.HandlerFunc(f.handler)}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

const trTestSecret = "s3cret-for-tests"

// writeProfile writes one profile folder under root, every file mode 600, the folder 700. A file
// whose content is "-" is left out.
func writeProfile(t *testing.T, root, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for f, body := range files {
		if body == "-" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// trProfileFiles is a valid loopback profile for addr.
func trProfileFiles(addr, products string) map[string]string {
	return map[string]string{"endpoint": addr + "\n", "credentials": "gaos:" + trTestSecret + "\n", "products": products}
}

// trTestConfig loads a one-profile folder pointing at addr.
func trTestConfig(t *testing.T, addr string) trackerConfig {
	t.Helper()
	root := t.TempDir()
	writeProfile(t, root, "acme", trProfileFiles(addr, "p-1 *\np-2 *\n"))
	ps, none := loadTrackerProfiles(root, func(string, ...any) {})
	if none != "" || len(ps) != 1 {
		t.Fatalf("fixture: no profile loaded: %s", none)
	}
	return ps[0]
}

// trTestLink is a link with one profile, "acme", to a fresh fake tracker; p-1 and p-2 may bind any code.
func trTestLink(t *testing.T, st Store, f *fakeTracker) *trackerLink {
	t.Helper()
	l := newTrackerLink(st, []trackerConfig{trTestConfig(t, startFakeTracker(t, f))})
	if c, _ := l.conn("acme"); c == nil || c.cl == nil {
		t.Fatalf("fixture: the tracker client is off")
	}
	return l
}

// ---------------------------------------------------------------- TC-1004

func TestTheTrackerCodecMatchesTheContract(t *testing.T) {
	raw, err := os.ReadFile("../pustaka/docs/downloads/task-tracker-v1.proto")
	if err != nil {
		t.Fatalf("the contract cannot be read: %v", err)
	}
	src := string(raw)
	if !strings.Contains(src, "package gaos.tasktracker.v1;") || !strings.Contains(src, "service TaskTracker {") ||
		trService != "gaos.tasktracker.v1.TaskTracker" {
		t.Fatalf("the codec's service is %s, the contract names another", trService)
	}
	for _, rpc := range []struct{ path, name string }{{trPathListPeople, "ListPeople"}, {trPathGetTask, "GetTask"},
		{trPathAddComment, "AddComment"}, {trPathRecordMerge, "RecordMerge"}} {
		if rpc.path != "/"+trService+"/"+rpc.name || !strings.Contains(src, "rpc "+rpc.name+"(") {
			t.Errorf("the codec's %s is %s, the contract says rpc %s", rpc.name, rpc.path, rpc.name)
		}
	}
	block := func(kind, name string) string {
		m := regexp.MustCompile(`(?s)` + kind + ` ` + name + ` \{(.*?)\n\}`).FindStringSubmatch(src)
		if m == nil {
			t.Fatalf("the contract has no %s %s", kind, name)
		}
		return m[1]
	}
	field := regexp.MustCompile(`(?m)^\s*(repeated )?(\w+) (\w+) = (\d+);`)
	type want struct {
		msg, name, typ string
		n              int
	}
	for _, w := range []want{
		{"ListPeopleRequest", "page", "int32", fListPeopleReqPage},
		{"ListPeopleRequest", "page_size", "int32", fListPeopleReqPageSize},
		{"Person", "id", "string", fPersonID},
		{"Person", "username", "string", fPersonUsername},
		{"Person", "display_name", "string", fPersonDisplayName},
		{"Person", "role", "string", fPersonRole},
		{"Person", "github_login", "string", fPersonGitHubLogin},
		{"Person", "github_verified", "bool", fPersonGitHubVerified},
		{"Person", "whatsapp", "string", fPersonWhatsApp},
		{"Person", "whatsapp_active", "bool", fPersonWhatsAppActive},
		{"ListPeopleResponse", "people", "repeated Person", fListPeopleRespPeople},
		{"ListPeopleResponse", "total", "int32", fListPeopleRespTotal},
		{"GetTaskRequest", "task_code", "string", fGetTaskReqCode},
		{"GetTaskResponse", "task", "Task", fGetTaskRespTask},
		{"Task", "code", "string", fTaskCode},
		{"Task", "product_code", "string", fTaskProductCode},
		{"Task", "state", "TaskState", fTaskState},
		{"Task", "qa_person_id", "string", fTaskQAPersonID},
		{"AddCommentRequest", "task_code", "string", fAddCommentReqCode},
		{"AddCommentRequest", "text", "string", fAddCommentReqText},
		// D-132
		{"Task", "url", "string", fTaskURL},
		{"Task", "title", "string", fTaskTitle},
		{"Task", "assignee_ids", "repeated string", fTaskAssignees},
		{"RecordMergeRequest", "task_code", "string", fRecordMergeReqCode},
		{"RecordMergeRequest", "product_code", "string", fRecordMergeReqProduct},
		{"RecordMergeRequest", "pr_url", "string", fRecordMergeReqPRURL},
		{"RecordMergeRequest", "person_id", "string", fRecordMergeReqPerson},
		{"RecordMergeRequest", "mark_dev_done", "bool", fRecordMergeReqDevDone},
		{"RecordMergeRequest", "confirm_nonce", "string", fRecordMergeReqNonce},
		{"RecordMergeResponse", "outcome", "MergeOutcome", fRecordMergeRespOutcome},
		{"RecordMergeResponse", "task", "Task", fRecordMergeRespTask},
		{"RecordMergeResponse", "reason", "string", fRecordMergeRespReason},
		{"RecordMergeResponse", "release_label", "string", fRecordMergeRespLabel},
		{"RecordMergeResponse", "confirm_nonce", "string", fRecordMergeRespNonce},
	} {
		found := false
		for _, m := range field.FindAllStringSubmatch(block("message", w.msg), -1) {
			if m[3] != w.name {
				continue
			}
			found = true
			n, _ := strconv.Atoi(m[4])
			typ := m[1] + m[2]
			if n != w.n || typ != w.typ {
				t.Errorf("the codec's %s.%s is %s = %d, the contract says %s = %d", w.msg, w.name, w.typ, w.n, typ, n)
			}
		}
		if !found {
			t.Errorf("the codec's %s.%s is not in the contract", w.msg, w.name)
		}
	}
	enum := block("enum", "TaskState")
	for name, n := range map[string]int{"TASK_STATE_UNSPECIFIED": taskStateUnspecified, "TASK_STATE_ACTIVE": taskStateActive,
		"TASK_STATE_ARCHIVED": taskStateArchived, "TASK_STATE_DELETED": taskStateDeleted} {
		if !regexp.MustCompile(`\b` + name + ` = ` + strconv.Itoa(n) + `;`).MatchString(enum) {
			t.Errorf("the codec's %s is %d, the contract says otherwise", name, n)
		}
	}
	if strings.Count(enum, "TASK_STATE_") != 4 {
		t.Errorf("the contract's TaskState has values the codec does not know")
	}
	merge := block("enum", "MergeOutcome")
	for name, n := range map[string]int{"MERGE_OUTCOME_UNSPECIFIED": mergeOutcomeUnspecified, "MERGE_OUTCOME_RECORDED": mergeOutcomeRecorded,
		"MERGE_OUTCOME_ALREADY": mergeOutcomeAlready, "MERGE_OUTCOME_NEEDS_DEV_DONE": mergeOutcomeNeedsDevDone,
		"MERGE_OUTCOME_REFUSED": mergeOutcomeRefused} {
		if !regexp.MustCompile(`\b` + name + ` = ` + strconv.Itoa(n) + `;`).MatchString(merge) {
			t.Errorf("the codec's %s is %d, the contract says otherwise", name, n)
		}
	}
	if strings.Count(merge, "MERGE_OUTCOME_") != 5 {
		t.Errorf("the contract's MergeOutcome has values the codec does not know")
	}
}

// ---------------------------------------------------------------- TC-839

func TestProtowireRoundTrip(t *testing.T) {
	var inner, w pbWriter
	inner.str(1, "nested")
	inner.uvarint(2, 300)
	w.uvarint(1, 1<<40)
	w.str(2, "héllo")
	w.bytes(3, inner.b)
	w.boolean(4, true)
	w.str(2, "last wins")
	// Unknown fields of every wire type: fixed64, fixed32, a group with a nested group, varint, bytes.
	w.tag(20, pbI64)
	w.b = append(w.b, 1, 2, 3, 4, 5, 6, 7, 8)
	w.tag(21, pbI32)
	w.b = append(w.b, 1, 2, 3, 4)
	w.tag(22, pbSGroup)
	w.uvarint(1, 7)
	w.tag(23, pbSGroup)
	w.str(1, "deep")
	w.tag(23, pbEGroup)
	w.tag(22, pbEGroup)
	w.uvarint(24, 9)
	w.str(25, "unknown")
	w.str(5, "after the unknown fields")

	m, err := pbParse(w.b)
	if err != nil {
		t.Fatalf("a message with unknown fields of every wire type did not parse: %v", err)
	}
	if m.uint(1) != 1<<40 || !m.boolean(4) || m.str(2) != "last wins" || m.str(5) != "after the unknown fields" {
		t.Errorf("the known fields read back wrong: %d %t %q %q", m.uint(1), m.boolean(4), m.str(2), m.str(5))
	}
	sub, err := m.msg(3)
	if err != nil || sub.str(1) != "nested" || sub.uint(2) != 300 {
		t.Errorf("the nested message read back as %v %v", sub, err)
	}
	if len(m[20]) != 0 || len(m[21]) != 0 || len(m[22]) != 0 {
		t.Error("a fixed-width field or a group was returned instead of skipped")
	}
	if missing, err := m.msg(30); err != nil || len(missing) != 0 || m.str(31) != "" || m.uint(32) != 0 {
		t.Error("an absent field must read as its zero value")
	}
	for name, bad := range map[string][]byte{
		"a truncated varint":     {0x08, 0x80},
		"a length past the end":  {0x12, 0x05, 'a'},
		"a field number of zero": {0x00, 0x01},
		"an unclosed group":      {0xb3, 0x01, 0x08, 0x01},
		"a mismatched group end": {0xb3, 0x01, 0xbc, 0x01},
		"a truncated fixed64":    {0xa1, 0x01, 1, 2},
	} {
		if _, err := pbParse(bad); err == nil {
			t.Errorf("%s parsed without an error", name)
		}
	}
	deep := bytes.Repeat([]byte{0xb3, 0x01}, 200) // 200 nested start-groups
	if _, err := pbParse(deep); err == nil {
		t.Error("groups nested past the depth cap parsed without an error")
	}
}

// ---------------------------------------------------------------- TC-840

func TestTrackerClientCalls(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := &fakeTracker{tasks: map[string]trTaskRow{"DEMO-FEATURE-00001": {Code: "DEMO-FEATURE-00001", State: taskStateActive, ProductCode: "DEMO", QAID: "u-qa"}},
		users: []trPerson{{ID: "u-1", Username: "dev.one", Name: "Dev One", Role: "Developer", WhatsApp: "6281234567890", WAActive: true, GitHub: "dev-one", Checked: true}}}
	l := trTestLink(t, nil, f)
	c, _ := l.conn("acme")
	cl := c.cl

	task, err := cl.getTask(ctx, "DEMO-FEATURE-00001", trPollTimeout)
	if err != nil || task.ProductCode != "DEMO" || task.QAID != "u-qa" || task.State != taskStateActive {
		t.Fatalf("GetTask answered %+v %v, want the task with its product and QA", task, err)
	}
	h := f.headers[0]
	if f.paths[0] != "/gaos.tasktracker.v1.TaskTracker/GetTask" || h.Get("Content-Type") != "application/grpc" ||
		h.Get("Te") != "trailers" || h.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("gaos:"+trTestSecret)) {
		t.Errorf("the call went to %s with headers %v; want the contract's path, application/grpc, te: trailers and the Basic credential", f.paths[0], h)
	}
	ps, total, err := cl.listPeople(ctx, 1)
	if err != nil || total != 1 || len(ps) != 1 || ps[0].WhatsApp != "6281234567890" || !ps[0].Checked || ps[0].GitHub != "dev-one" || ps[0].Role != "Developer" {
		t.Errorf("ListPeople answered %+v total %d %v", ps, total, err)
	}
	if err := cl.addComment(ctx, "DEMO-FEATURE-00001", "a note"); err != nil || len(f.comments) != 1 || f.comments[0] != "DEMO-FEATURE-00001|a note" {
		t.Errorf("AddComment sent %v %v", f.comments, err)
	}
	if _, err := cl.getTask(ctx, "DEMO-FEATURE-09999", trPollTimeout); !errors.Is(err, errTrackerNotFound) {
		t.Errorf("an unknown task answered %v, want errTrackerNotFound", err)
	}

	// Each status class, on a fresh client so the breaker of one case does not hide the next.
	sentinel := "grpc-message-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	for _, cs := range []struct {
		force, mode string
		want        error
	}{
		{"5", "", errTrackerNotFound}, {"7", "", errTrackerAuth}, {"8", "", errTrackerAuth}, {"16", "", errTrackerAuth},
		{"3", "", errTrackerInvalid}, {"14", "", errTrackerUnavailable}, {"13", "", errTrackerUnavailable},
		{"12", "", errTrackerUnavailable},
		{"", "trailers-only-ok", errTrackerUnavailable}, {"", "big", errTrackerUnavailable}, {"", "two-frames", errTrackerUnavailable},
	} {
		f.set(func(f *fakeTracker) { f.force, f.forceMsg, f.mode = cs.force, sentinel, cs.mode })
		fresh := newTrackerClient(c.cfg)
		_, err := fresh.getTask(ctx, "DEMO-FEATURE-00001", trPollTimeout)
		if !errors.Is(err, cs.want) {
			t.Errorf("status %q mode %q answered %v, want %v", cs.force, cs.mode, err, cs.want)
		}
		if err != nil && strings.Contains(err.Error(), sentinel) {
			t.Errorf("an error carries the tracker's grpc-message: %v", err)
		}
	}
	f.set(func(f *fakeTracker) { f.force, f.mode = "", "slow" })
	if _, err := newTrackerClient(c.cfg).getTask(ctx, "DEMO-FEATURE-00001", 50*time.Millisecond); !errors.Is(err, errTrackerUnavailable) {
		t.Errorf("a call past its deadline answered %v, want errTrackerUnavailable", err)
	}
	if strings.Contains(logs.String(), sentinel) || strings.Contains(logs.String(), trTestSecret) {
		t.Errorf("the log carries the tracker's message or the credential: %s", logs.String())
	}
}

// ---------------------------------------------------------------- TC-841

func TestTrackerConfig(t *testing.T) {
	// TLS to a pinned certificate: a loopback server with ca.pem is reached over TLS 1.3 and h2.
	f := &fakeTracker{tasks: map[string]trTaskRow{"DEMO-FEATURE-00001": {Code: "DEMO-FEATURE-00001", ProductCode: "DEMO", State: taskStateActive}}}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(f.handler))
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	root := t.TempDir()
	files := trProfileFiles(strings.TrimPrefix(ts.URL, "https://"), "p-1 DEMO\n")
	files["ca.pem"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}))
	writeProfile(t, root, "acme", files)
	ps, _ := loadTrackerProfiles(root, func(string, ...any) {})
	if len(ps) != 1 {
		t.Fatal("the profile did not load")
	}
	c := ps[0]
	cl := newTrackerClient(c)
	if cl == nil || c.plain || !strings.HasPrefix(cl.base, "https://") {
		t.Fatalf("ca.pem must give a TLS client: %+v", c.why)
	}
	if task, err := cl.getTask(context.Background(), "DEMO-FEATURE-00001", trCallTimeout); err != nil || task.ProductCode != "DEMO" {
		t.Errorf("the call over TLS to the pinned certificate answered %+v %v", task, err)
	}
	// A private address with ca.pem is on over TLS.
	files["endpoint"] = "10.0.0.5:9095"
	writeProfile(t, root, "acme", files)
	if ps, _ := loadTrackerProfiles(root, func(string, ...any) {}); !ps[0].on() || ps[0].plain {
		t.Errorf("a private address with ca.pem must be on over TLS: %q", ps[0].why)
	}
	// Only the configured address is dialled.
	tr := cl.hc.Transport.(*http.Transport)
	if _, err := tr.DialContext(context.Background(), "tcp", "127.0.0.2:"+cl.cfg.port); err == nil {
		t.Error("the transport dialled an address other than the configured one")
	}
	if _, err := tr.DialContext(context.Background(), "tcp", "127.0.0.1:1"); err == nil {
		t.Error("the transport dialled another port")
	}
}

// ---------------------------------------------------------------- TC-1005, TC-1006, TC-1007

func TestTrackerProfilesLoad(t *testing.T) {
	root := t.TempDir()
	writeProfile(t, root, "acme", trProfileFiles("127.0.0.1:9095", "# who may bind\np-1 DEMO   # the main one\n\np-2 *\n"))
	writeProfile(t, root, "beta", trProfileFiles("127.0.0.1:9096", "p-3 BETA\n"))
	ps, none := loadTrackerProfiles(root, func(string, ...any) {})
	if none != "" || len(ps) != 2 || ps[0].name != "acme" || ps[1].name != "beta" {
		t.Fatalf("two valid profiles gave %d (%s)", len(ps), none)
	}
	for _, p := range ps {
		if !p.on() || p.state() != "on" {
			t.Errorf("profile %s is %q, want on", p.name, p.state())
		}
	}
	if ps[0].products["p-1"] != "DEMO" || ps[0].products["p-2"] != "*" || len(ps[0].products) != 2 {
		t.Errorf("the products lines read as %v", ps[0].products)
	}
	l := newTrackerLink(nil, ps)
	a, _ := l.conn("acme")
	if !a.allows("p-1", "demo") || a.allows("p-1", "OTHER") || !a.allows("p-2", "ANY") || a.allows("p-3", "BETA") {
		t.Error("allows must follow the products lines, the code without regard to case")
	}
}

func TestTrackerProfileSkips(t *testing.T) {
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, f) }
	if ps, none := loadTrackerProfiles("", logf); ps != nil || !strings.Contains(none, "not set") {
		t.Errorf("an unset GAOS_TRACKERS_DIR gave %d profile(s), %q", len(ps), none)
	}
	if ps, none := loadTrackerProfiles(filepath.Join(t.TempDir(), "missing"), logf); ps != nil || none == "" || len(logs) != 1 {
		t.Errorf("a missing GAOS_TRACKERS_DIR gave %d profile(s), %q, %d log line(s)", len(ps), none, len(logs))
	}
	root := t.TempDir()
	real := writeProfile(t, t.TempDir(), "real", trProfileFiles("127.0.0.1:9095", "p-1 *\n"))
	if err := os.Symlink(real, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	writeProfile(t, root, "Bad_Name", trProfileFiles("127.0.0.1:9095", "p-1 *\n"))
	_ = os.WriteFile(filepath.Join(root, "stray"), []byte("x"), 0o600)
	logs = nil
	if ps, _ := loadTrackerProfiles(root, logf); len(ps) != 0 || len(logs) != 3 {
		t.Errorf("a linked folder, a bad name and a plain file gave %d profile(s) and %d log line(s): %v", len(ps), len(logs), logs)
	}
}

func TestTrackerProfileRefusals(t *testing.T) {
	base := func() map[string]string { return trProfileFiles("127.0.0.1:9095", "p-1 *\n") }
	load := func(files map[string]string, tweak func(dir string)) trackerConfig {
		t.Helper()
		root := t.TempDir()
		dir := writeProfile(t, root, "acme", files)
		if tweak != nil {
			tweak(dir)
		}
		ps, _ := loadTrackerProfiles(root, func(string, ...any) {})
		if len(ps) != 1 {
			t.Fatal("the profile was not loaded at all")
		}
		return ps[0]
	}
	with := func(k, v string) map[string]string { f := base(); f[k] = v; return f }
	other := filepath.Join(t.TempDir(), "other-secret")
	_ = os.WriteFile(other, []byte("someone:else"), 0o600)
	for name, cs := range map[string]struct {
		files map[string]string
		tweak func(string)
		want  string
	}{
		"no endpoint":            {with("endpoint", "-"), nil, "endpoint is missing"},
		"a host name":            {with("endpoint", "tracker.example.org:9095"), nil, "IP literal"},
		"no port":                {with("endpoint", "10.0.0.5"), nil, "ip:port"},
		"no ca.pem off loopback": {with("endpoint", "10.0.0.5:9095"), nil, "TLS only"},
		"a ca.pem with no PEM":   {with("ca.pem", "not a certificate"), nil, "no PEM"},
		"credentials at 0644": {base(), func(d string) { _ = os.Chmod(filepath.Join(d, "credentials"), 0o644) },
			"credentials must be mode 600"},
		"a linked credentials": {with("credentials", "-"), func(d string) { _ = os.Symlink(other, filepath.Join(d, "credentials")) },
			"credentials is a symbolic link"},
		"a group-writable endpoint": {base(), func(d string) { _ = os.Chmod(filepath.Join(d, "endpoint"), 0o620) },
			"endpoint must be mode 600"},
		"no products":             {with("products", "-"), nil, "products is missing"},
		"a bad products line":     {with("products", "p-1\n"), nil, "products line 1"},
		"an id-only credential":   {with("credentials", "gaos\n"), nil, "client-id:secret"},
		"a folder open to others": {base(), func(d string) { _ = os.Chmod(d, 0o755) }, "mode 700"},
	} {
		c := load(cs.files, cs.tweak)
		if c.on() || !strings.Contains(c.why, cs.want) || !strings.HasPrefix(c.state(), "unusable: ") {
			t.Errorf("%s gave %q, want unusable naming %q", name, c.state(), cs.want)
		}
		if strings.Contains(c.why, trTestSecret) || strings.Contains(c.why, "someone") {
			t.Errorf("%s: the reason carries a file's content: %q", name, c.why)
		}
	}
	if c := load(with("credentials", "\n"), nil); c.on() || c.why != "" || c.off == "" || !strings.HasPrefix(c.state(), "off") {
		t.Errorf("an empty credentials must be off, not unusable: %q", c.state())
	}

	// A credentials replaced by a link after load is refused on the reload.
	root := t.TempDir()
	dir := writeProfile(t, root, "acme", base())
	ps, _ := loadTrackerProfiles(root, func(string, ...any) {})
	cl := newTrackerClient(ps[0])
	cl.mu.Lock()
	cl.authOpen, cl.authAt, cl.authMod = true, time.Unix(0, 0), time.Time{}
	cl.mu.Unlock()
	_ = os.Remove(filepath.Join(dir, "credentials"))
	_ = os.Symlink(other, filepath.Join(dir, "credentials"))
	cl.allow()
	if cl.user == "someone" {
		t.Error("the reload followed a link to another file")
	}
}

// ---------------------------------------------------------------- TC-1008

func TestTrackerUncheckedState(t *testing.T) {
	ctx := context.Background()
	f := &fakeTracker{tasks: map[string]trTaskRow{
		"DEMO-FEATURE-00001": {Code: "DEMO-FEATURE-00001", ProductCode: "DEMO", State: taskStateUnspecified},
		"DEMO-FEATURE-00002": {Code: "DEMO-FEATURE-00002", ProductCode: "DEMO", State: 9},
		"DEMO-FEATURE-00003": {Code: "DEMO-FEATURE-00003", ProductCode: "DEMO", State: taskStateActive},
	}}
	l := trTestLink(t, nil, f)
	c, _ := l.conn("acme")
	b := ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "acme", ProductCode: "DEMO"}
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	for i := 0; i < 5; i++ {
		for _, code := range []string{"DEMO-FEATURE-00001", "DEMO-FEATURE-00002"} {
			v, err := l.check(ctx, c, b, code, true)
			if err != nil || v.Result != "unchecked" {
				t.Fatalf("%s answered %+v %v, want unchecked", code, v, err)
			}
		}
	}
	if c.cl.breaker() != "" {
		t.Errorf("unchecked answers opened the breaker: %q", c.cl.breaker())
	}
	f.set(func(f *fakeTracker) { f.mode = "no-task" })
	if v, err := l.check(ctx, c, b, "DEMO-FEATURE-00003", false); err != nil || v.Result != "unchecked" {
		t.Errorf("OK without a task answered %+v %v, want unchecked", v, err)
	}
	f.set(func(f *fakeTracker) { f.mode = "" })
	calls := f.calls()
	if v, _ := l.check(ctx, c, b, "DEMO-FEATURE-00003", false); v.Result != "unchecked" || f.calls() != calls {
		t.Error("an unchecked result must stand from the cache inside 5 minutes")
	}
	now = now.Add(trUncheckedFresh)
	if v, _ := l.check(ctx, c, b, "DEMO-FEATURE-00003", false); v.Result != "ok" || f.calls() != calls+1 {
		t.Errorf("after 5 minutes an unchecked code must be asked again: %+v", v)
	}
	if n, all := c.uncheckedRecent(); n != 9 || all {
		t.Errorf("the window holds %d unchecked (all %t), want 9 of 10", n, all)
	}
	_, _ = l.check(ctx, c, b, "DEMO-FEATURE-00001", true)
	if n, all := c.uncheckedRecent(); n != 9 || all {
		t.Errorf("after one more the window holds %d unchecked, want 9", n)
	}
	for i := 0; i < trRecentLookups; i++ {
		_, _ = l.check(ctx, c, b, "DEMO-FEATURE-00001", true)
	}
	if _, all := c.uncheckedRecent(); !all {
		t.Error("ten unchecked lookups in a row must mark the window all-unchecked")
	}
}

// ---------------------------------------------------------------- TC-842

func TestTrackerBreaker(t *testing.T) {
	ctx := context.Background()
	f := &fakeTracker{force: "16"}
	cfg := trTestConfig(t, startFakeTracker(t, f))
	auth := cfg.authPath
	cl := newTrackerClient(cfg)
	now := time.Unix(1_000_000, 0)
	cl.now = func() time.Time { return now }

	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerAuth) {
		t.Fatalf("a refused credential answered %v", err)
	}
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerPaused) || f.calls() != 1 || cl.breaker() != "auth" {
		t.Errorf("after an auth failure the next call answered %v after %d call(s), breaker %q; want paused with no call", err, f.calls(), cl.breaker())
	}
	f.set(func(f *fakeTracker) { f.force = "" })
	_ = os.WriteFile(auth, []byte("gaos:rotated"), 0o600)
	later := time.Now().Add(time.Minute)
	_ = os.Chtimes(auth, later, later)
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerNotFound) || f.calls() != 2 {
		t.Errorf("a changed credential file must close the latch: %v after %d call(s)", err, f.calls())
	}
	if h := f.headers[1].Get("Authorization"); h != "Basic "+base64.StdEncoding.EncodeToString([]byte("gaos:rotated")) {
		t.Errorf("the call after the change did not use the new credential: %s", h)
	}
	f.set(func(f *fakeTracker) { f.force = "8" })
	_, _ = cl.getTask(ctx, "X-1", trPollTimeout)
	now = now.Add(59 * time.Minute)
	if cl.allow() {
		t.Error("the auth latch opened before an hour passed")
	}
	now = now.Add(time.Minute)
	if !cl.allow() {
		t.Error("the auth latch is still closed after an hour")
	}

	// A file rewritten before the failure (a rotation racing a call) reloads at once, and the
	// breaker's own check clears the latch, not only a call.
	_ = os.WriteFile(auth, []byte("gaos:third"), 0o600)
	later2 := later.Add(time.Minute)
	_ = os.Chtimes(auth, later2, later2)
	f.set(func(f *fakeTracker) { f.force = "16" })
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerAuth) {
		t.Fatalf("the stale credential answered %v", err)
	}
	if b := cl.breaker(); b != "" {
		t.Errorf("a credential file rewritten before the failure must clear the latch, breaker %q", b)
	}
	f.set(func(f *fakeTracker) { f.force = "5" })
	k := f.calls()
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerNotFound) || f.calls() != k+1 {
		t.Errorf("the call after the rotation did not go through: %v", err)
	}
	if h := f.headers[k].Get("Authorization"); h != "Basic "+base64.StdEncoding.EncodeToString([]byte("gaos:third")) {
		t.Errorf("the call after the rotation did not use the rotated credential: %s", h)
	}

	// Unavailable: three in a row open it for a minute, then each failure doubles the wait.
	f.set(func(f *fakeTracker) { f.force = "14" })
	for i := 0; i < 3; i++ {
		_, _ = cl.getTask(ctx, "X-1", trPollTimeout)
	}
	n := f.calls()
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerPaused) || f.calls() != n || cl.breaker() != "unavailable" {
		t.Errorf("three unavailable answers must pause the calls: %v, %d call(s)", err, f.calls()-n)
	}
	now = now.Add(time.Minute)
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerUnavailable) || f.calls() != n+1 {
		t.Errorf("after a minute one call must go through: %v", err)
	}
	now = now.Add(time.Minute)
	if cl.allow() {
		t.Error("after a fourth failure the wait did not double to two minutes")
	}
	now = now.Add(time.Minute)
	if !cl.allow() {
		t.Error("the doubled wait did not end after two minutes")
	}
	for i := 0; i < 10; i++ {
		now = now.Add(time.Hour)
		_, _ = cl.getTask(ctx, "X-1", trPollTimeout)
	}
	if cl.backoff != trBackoffCap {
		t.Errorf("the backoff grew to %s, want the 30-minute cap", cl.backoff)
	}
	f.set(func(f *fakeTracker) { f.force = "5" })
	now = now.Add(time.Hour)
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerNotFound) || cl.breaker() != "" || cl.backoff != 0 {
		t.Errorf("an answer must close the breaker: %v, breaker %q", err, cl.breaker())
	}
}

// ---------------------------------------------------------------- TC-843

func TestTrackerPeopleDirectory(t *testing.T) {
	ctx := context.Background()
	f := &fakeTracker{}
	for i := 0; i < 150; i++ {
		f.users = append(f.users, trPerson{ID: "u-" + itoa(i), Username: "user" + itoa(i), Name: "User " + itoa(i), Role: "Developer"})
	}
	f.users[0] = trPerson{ID: "u-0", Username: "dev.one", Name: "Dev One", Role: "Developer", WhatsApp: "6281234567890", WAActive: true, GitHub: "Dev-One", Checked: true}
	f.users[1] = trPerson{ID: "u-1", Username: "qa.one", Name: "QA One", Role: "QA", WhatsApp: "6289876543210", WAActive: false, GitHub: "qa-one", Checked: true}
	f.users[2] = trPerson{ID: "u-2", Username: "twin.a", GitHub: "twin", Checked: true, WhatsApp: "0812345", WAActive: true}
	f.users[3] = trPerson{ID: "u-3", Username: "twin.b", GitHub: "TWIN", Checked: true}
	f.users[4] = trPerson{ID: "u-4", Username: "unchecked", GitHub: "unchecked", Checked: false, WhatsApp: "6280000000001", WAActive: true}
	f.users[149] = trPerson{ID: "", Username: "no-id"}
	l := trTestLink(t, nil, f)
	c, _ := l.conn("acme")
	d := c.people
	if err := d.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(); got != 2 {
		t.Errorf("150 people took %d ListPeople call(s), want 2 pages of 100", got)
	}
	s := d.snapshot()
	if s.Counts != (trCounts{People: 149, Linked: 4, Usable: 2, Conflicts: 1}) || s.Capped {
		t.Errorf("the counts are %+v (capped %t), want 149 people, 4 GitHub-linked, 2 usable numbers, 1 login conflict", s.Counts, s.Capped)
	}
	if p, ok := d.login("dev-one"); !ok || p.ID != "u-0" || !p.usable() || p.jid() != "6281234567890@s.whatsapp.net" {
		t.Errorf("a checked login, matched without case, must find its person and number: %+v %t", p, ok)
	}
	if p, ok := d.login("qa-one"); !ok || p.usable() {
		t.Error("a person with WhatsApp switched off must be found but not usable")
	}
	if _, ok := d.login("twin"); ok {
		t.Error("a login two checked people hold must route to nobody")
	}
	if _, ok := d.login("unchecked"); ok {
		t.Error("an unchecked GitHub login must not route")
	}
	if p, ok := d.person("u-1"); !ok || p.Role != "QA" {
		t.Error("a person must be found by id")
	}

	// A failed refresh keeps the directory, marked stale.
	f.set(func(f *fakeTracker) { f.fail = errors.New("down") })
	if err := d.refresh(ctx); err == nil {
		t.Fatal("a failed page did not fail the refresh")
	}
	if s := d.snapshot(); !s.Loaded || s.LastErr != "unavailable" || s.Counts.People != 149 {
		t.Errorf("a failed refresh must keep the directory with its error class: %+v", s.Counts)
	}
	if _, ok := d.login("dev-one"); !ok {
		t.Error("a failed refresh dropped the directory")
	}

	// Run with no enabled binding empties it, and calls nothing.
	f.set(func(f *fakeTracker) { f.fail = nil })
	before := f.calls()
	d.enabled = func(context.Context) bool { return false }
	ctx2, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { d.Run(ctx2); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for d.snapshot().Loaded && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if s := d.snapshot(); s.Loaded || len(s.People) != 0 || f.calls() != before {
		t.Errorf("with no binding the directory must be empty and nothing called: %d people, %d call(s)", len(s.People), f.calls()-before)
	}
}

// ---------------------------------------------------------------- D-132: RecordMerge

func TestTrackerRecordMergeCodec(t *testing.T) {
	ctx := context.Background()
	f := &fakeTracker{tasks: map[string]trTaskRow{"DEMO-FEATURE-00001": {Code: "DEMO-FEATURE-00001", ProductCode: "DEMO",
		State: taskStateActive, URL: "https://tracker.example/tasks/DEMO-FEATURE-00001", Title: "Export the ledger",
		Assignees: []string{"u-1", "u-2"}}}}
	f.merge = func(r trMergeReq) trMergeAnswer {
		return trMergeAnswer{Outcome: mergeOutcomeNeedsDevDone, Task: f.tasks[r.Code], Nonce: "nonce-1"}
	}
	l := trTestLink(t, nil, f)
	c, _ := l.conn("acme")
	task, err := c.cl.getTask(ctx, "DEMO-FEATURE-00001", trPollTimeout)
	if err != nil || task.URL != "https://tracker.example/tasks/DEMO-FEATURE-00001" || task.Title != "Export the ledger" ||
		len(task.Assignees) != 2 || task.Assignees[1] != "u-2" {
		t.Fatalf("GetTask answered %+v %v, want the url, the title and both assignees", task, err)
	}
	a, err := c.cl.recordMerge(ctx, "DEMO-FEATURE-00001", "DEMO", "https://github.com/acme/shop/pull/7", "u-1", false, "", trCallTimeout)
	if err != nil || a.Outcome != mergeOutcomeNeedsDevDone || a.Nonce != "nonce-1" || a.Task.Title != "Export the ledger" {
		t.Fatalf("RecordMerge answered %+v %v, want NEEDS_DEV_DONE with the nonce and the task", a, err)
	}
	got := f.mergeCalls()
	if len(got) != 1 || got[0] != (trMergeReq{Code: "DEMO-FEATURE-00001", Product: "DEMO", PRURL: "https://github.com/acme/shop/pull/7", Person: "u-1"}) {
		t.Errorf("the tracker received %+v, want the code, the product code, the PR URL and the person, no nonce", got)
	}
	f.set(func(f *fakeTracker) {
		f.merge = func(r trMergeReq) trMergeAnswer { return trMergeAnswer{Outcome: mergeOutcomeRecorded} }
	})
	if _, err := c.cl.recordMerge(ctx, "DEMO-FEATURE-00001", "DEMO", "u", "u-1", true, "nonce-1", trCallTimeout); err != nil {
		t.Fatalf("the accept answered %v", err)
	}
	if got := f.mergeCalls(); !got[1].DevDone || got[1].Nonce != "nonce-1" {
		t.Errorf("the accept sent %+v, want mark_dev_done with the nonce", got[1])
	}
	f.set(func(f *fakeTracker) {
		f.merge = func(r trMergeReq) trMergeAnswer { return trMergeAnswer{Outcome: 9} }
	})
	if _, err := c.cl.recordMerge(ctx, "DEMO-FEATURE-00001", "DEMO", "u", "u-1", false, "", trCallTimeout); !errors.Is(err, errTrackerUnchecked) {
		t.Errorf("an outcome GAOS does not know answered %v, want errTrackerUnchecked", err)
	}
}

func TestTrackerRecordMergeNeverTripsTheBreaker(t *testing.T) {
	ctx := context.Background()
	for _, cs := range []struct {
		name          string
		http          int
		force         string
		devDone, slow bool
		want          error
		pause         string
		devDoneOff    bool
	}{
		{name: "unimplemented", force: "12", want: errTrackerNoMerge, pause: "nomerge"},
		{name: "not granted", force: "7", want: errTrackerNoMerge, pause: "nomerge"},
		{name: "http 404", http: http.StatusNotFound, want: errTrackerNoMerge, pause: "nomerge"},
		{name: "http 501", http: http.StatusNotImplemented, want: errTrackerNoMerge, pause: "nomerge"},
		{name: "stop calling", force: "8", want: errTrackerPaused, pause: "asked to stop"},
		{name: "credential", force: "16", want: errTrackerAuth, pause: "credential refused"},
		{name: "unavailable", force: "14", want: errTrackerUnavailable, pause: "unavailable"},
		{name: "timeout", slow: true, want: errTrackerUnavailable, pause: "unavailable"},
		{name: "dev-done not granted", force: "7", devDone: true, want: errTrackerNoDevDone, devDoneOff: true},
		{name: "not found", force: "5", want: errTrackerNotFound},
	} {
		f := &fakeTracker{}
		cfg := trTestConfig(t, startFakeTracker(t, f))
		cl := newTrackerClient(cfg)
		now := time.Unix(2_000_000, 0)
		cl.now = func() time.Time { return now }
		f.set(func(f *fakeTracker) {
			f.mergeHTTP, f.mergeForce = cs.http, cs.force
			if cs.slow {
				f.mode = "slow"
			}
		})
		timeout := trCallTimeout
		if cs.slow {
			timeout = 50 * time.Millisecond
		}
		_, err := cl.recordMerge(ctx, "X-1", "X", "u", "p", cs.devDone, "n", timeout)
		if !errors.Is(err, cs.want) {
			t.Errorf("%s: RecordMerge answered %v, want %v", cs.name, err, cs.want)
		}
		if b := cl.breaker(); b != "" {
			t.Errorf("%s: RecordMerge moved the shared breaker to %q", cs.name, b)
		}
		paused, why := cl.mergePaused(now)
		if paused != (cs.pause != "") || why != cs.pause {
			t.Errorf("%s: the merge pause is %v %q, want %q", cs.name, paused, why, cs.pause)
		}
		if cl.devDoneOff(now) != cs.devDoneOff {
			t.Errorf("%s: confirmations off is %v, want %v", cs.name, cl.devDoneOff(now), cs.devDoneOff)
		}
	}
	// The shared mapping is unchanged: 7 from GetTask still latches the breaker.
	f := &fakeTracker{force: "7"}
	cl := newTrackerClient(trTestConfig(t, startFakeTracker(t, f)))
	if _, err := cl.getTask(ctx, "X-1", trPollTimeout); !errors.Is(err, errTrackerAuth) || cl.breaker() != "auth" {
		t.Errorf("PERMISSION_DENIED from GetTask answered %v with breaker %q, want the auth latch", err, cl.breaker())
	}
}

func TestTrackerWebBase(t *testing.T) {
	root := t.TempDir()
	files := trProfileFiles("127.0.0.1:1", "p-1 *\n")
	files["web"] = "https://tracker.example/app/\n"
	writeProfile(t, root, "acme", files)
	bad := trProfileFiles("127.0.0.1:1", "p-1 *\n")
	bad["web"] = "http://tracker.example/app"
	writeProfile(t, root, "bent", bad)
	ps, _ := loadTrackerProfiles(root, func(string, ...any) {})
	if len(ps) != 2 {
		t.Fatalf("fixture: %d profiles loaded", len(ps))
	}
	good, bent := ps[0], ps[1]
	if good.web == nil || good.webWhy != "" {
		t.Fatalf("a valid web file was refused: %q", good.webWhy)
	}
	if bent.webWhy != trWebWhy || bent.web != nil || bent.why != "" || !bent.on() {
		t.Errorf("a malformed web file gave web %v, webWhy %q, why %q; want the fixed reason and a usable profile", bent.web, bent.webWhy, bent.why)
	}
	if strings.Contains(bent.webWhy, "tracker.example") {
		t.Errorf("webWhy echoes the file: %q", bent.webWhy)
	}
	for raw, want := range map[string]string{
		"https://tracker.example/app/tasks/X-1":                   "https://tracker.example/app/tasks/X-1",
		"https://tracker.example.evil.test/app/tasks/1":           "",
		"https://tracker.example/other/X-1":                       "",
		"http://tracker.example/app/tasks/X-1":                    "",
		"https://tracker.example/app/tasks/X 1":                   "",
		"https://tracker.example/app/" + strings.Repeat("a", 300): "",
	} {
		if got := good.taskLink(raw); got != want {
			t.Errorf("taskLink(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := bent.taskLink("https://tracker.example/app/x"); got != "" {
		t.Errorf("a profile without a web base showed a task link: %q", got)
	}
}
