package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The labels of AI work and the requested re-review (D-158, docs/designs/re-review-labels.md §13). Every name
// is invented (D-085). hub is one GitHub repository, behind the real client.

type hub struct {
	mu      sync.Mutex
	pr      ghPR
	labels  map[string]map[string]string // the repository's: name -> what it was created with
	revs    []ghReviewRead
	events  []map[string]any
	perms   map[string]string
	fail    map[string]int // "METHOD path-suffix" -> status
	calls   []string
	posted  []string
	kinds   []string
	drop    []string // the dismissal messages
	onWrite func(call string)
	files   []ghFile
}

const hubSelf = "gaos-bot"

func newHub() *hub {
	h := &hub{labels: map[string]map[string]string{}, perms: map[string]string{"dev": "write", "helper": "triage"}, fail: map[string]int{},
		files: []ghFile{{Filename: "a.go", Status: "added", Additions: 1, Patch: "@@ -0,0 +1 @@\n+x"}}}
	h.pr = openPR()
	h.pr.Number, h.pr.User.Login, h.pr.Head.SHA, h.pr.Head.Ref, h.pr.Base.Ref, h.pr.ChangedFiles = 42, "dev", hubHead(1), "feature/x", "develop", 1
	return h
}

func hubHead(n int) string { return strings.Repeat(strconv.Itoa(n), 40) }

func (h *hub) label(names ...string) {
	for _, n := range names {
		h.pr.Labels = append(h.pr.Labels, struct {
			Name string `json:"name"`
		}{n})
	}
}

// ask is a person who adds a label on GitHub.
func (h *hub) ask(login, label string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.label(label)
	h.events = append(h.events, map[string]any{"event": "labeled", "actor": map[string]string{"login": login}, "label": map[string]string{"name": label}})
}

func (h *hub) push(n int) {
	h.mu.Lock()
	h.pr.Head.SHA = hubHead(n)
	h.mu.Unlock()
}

func (h *hub) count(part string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		if strings.Contains(c, part) {
			n++
		}
	}
	return n
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/repos/loop/laundry-api/")
	call := r.Method + " " + path
	h.calls = append(h.calls, call)
	if h.onWrite != nil && r.Method != "GET" {
		h.onWrite(call)
	}
	if s := h.fail[call]; s != 0 {
		w.WriteHeader(s)
		return
	}
	var in map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	str := func(k string) string { s, _ := in[k].(string); return s }
	switch {
	case call == "GET /user":
		out(map[string]string{"login": hubSelf})
	case call == "GET pulls/42":
		out(h.pr)
	case call == "GET pulls/42/files":
		out(h.files)
	case call == "GET pulls/42/reviews":
		out(h.revs)
	case call == "POST pulls/42/reviews":
		id := int64(len(h.revs) + 1)
		state := map[string]string{ghEventComment: "COMMENTED", ghEventRequestChanges: "CHANGES_REQUESTED"}[str("event")]
		commit := str("commit_id")
		if commit == "" {
			commit = h.pr.Head.SHA
		}
		h.revs = append(h.revs, review(id, state, hubSelf, commit, str("body")))
		h.posted, h.kinds = append(h.posted, str("body")), append(h.kinds, str("event"))
		out(map[string]any{"id": id})
	case strings.HasSuffix(call, "/dismissals"):
		id, _ := strconv.ParseInt(strings.Split(path, "/")[3], 10, 64)
		for i := range h.revs {
			if h.revs[i].ID == id {
				h.revs[i].State = "DISMISSED"
			}
		}
		h.drop = append(h.drop, fmt.Sprintf("%s %d %s", r.Method, id, str("message")))
		out(map[string]any{})
	case call == "GET issues/42/events":
		out(h.events)
	case strings.HasPrefix(call, "GET collaborators/"):
		out(map[string]string{"permission": h.perms[strings.Split(path, "/")[1]]})
	case call == "POST issues/42/labels":
		for _, l := range in["labels"].([]any) {
			h.label(l.(string))
		}
		out([]any{})
	case strings.HasPrefix(call, "DELETE issues/42/labels/"):
		name, had := strings.TrimPrefix(path, "issues/42/labels/"), len(h.pr.Labels)
		h.pr.Labels = slices.DeleteFunc(h.pr.Labels, func(l struct {
			Name string `json:"name"`
		}) bool {
			return l.Name == name
		})
		if len(h.pr.Labels) == had {
			w.WriteHeader(404)
		}
		out([]any{})
	case call == "POST labels":
		h.labels[str("name")] = map[string]string{"color": str("color"), "text": str("description")}
		out(map[string]any{})
	case strings.HasPrefix(call, "GET labels/"):
		name, _ := url.PathUnescape(strings.TrimPrefix(path, "labels/"))
		if _, ok := h.labels[name]; !ok {
			w.WriteHeader(404)
		}
		out(map[string]any{})
	default:
		w.WriteHeader(404)
	}
}

// askEnv is p-1, configured with a reviewer, following loop/laundry-api: the flow, the poller and the reviewer
// against one hub.
type askEnv struct {
	*hub
	st   *MemStore
	gh   *ghClient
	flow *prFlow
	rv   *prReviewer
	poll *fixPRPoller
	now  time.Time
	logs []string
	told []string
}

func newAskEnv(t *testing.T) *askEnv {
	t.Helper()
	e := &askEnv{hub: newHub(), st: NewMemStore(1), now: time.Now()}
	e.st.mu.Lock()
	m := e.st.masterPtr("p-1")
	if !productOwns(m.Repos, "loop", "laundry-api") {
		m.Repos = append(m.Repos, "loop/laundry-api")
	}
	e.st.mu.Unlock()
	configure(t, e.st, "a-10")
	e.start(t)
	return e
}

// start is a boot: every cache is empty, the store stays.
func (e *askEnv) start(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(e.hub)
	t.Cleanup(srv.Close)
	logf := func(f string, a ...any) { e.logs = append(e.logs, fmt.Sprintf(f, a...)) }
	tell := func(_ context.Context, _ TaskRecord, _, text string) { e.told = append(e.told, text) }
	e.gh = &ghClient{token: "ghp_token", base: srv.URL, hc: srv.Client(), logf: logf}
	fg := newForges(e.gh, nil)
	e.flow = &prFlow{st: e.st, gh: fg, rv: e.gh, ctx: &prContextCache{}, logf: logf, tell: tell}
	e.flow.labels = newAILabeler(e.st, fg, logf)
	e.flow.labels.now = func() time.Time { return e.now }
	e.rv = &prReviewer{st: e.st, gh: fg, rd: fg, cache: e.flow.ctx, logf: logf, tell: tell}
	e.flow.landed = e.rv.landed
	e.poll = newFixPRPoller(e.st, e.gh)
	e.poll.logf, e.poll.now = logf, func() time.Time { return e.now }
	e.poll.labels, e.poll.reReview, e.poll.resize = e.flow.labels, e.flow.reReview, e.flow.resize
}

func (e *askEnv) event(typ, label string) {
	e.flow.handle(context.Background(), PREvent{Kind: "github", Type: typ, Org: "loop", Repo: "laundry-api", PRNumber: 42, Title: "A change", Label: label})
}

func (e *askEnv) pass() {
	e.now = e.now.Add(6 * time.Minute)
	e.poll.Pass(context.Background())
}

func (e *askEnv) card(round int) *TaskRecord {
	job := prJobReviewer
	if round > 1 {
		job += "-r" + strconv.Itoa(round)
	}
	return cardByKey(e.st, "loop/laundry-api#42:"+job)
}

func (e *askEnv) row() PullRequest {
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	return e.st.pullRequests[pullRequestKey("p-1", "loop/laundry-api", 42)]
}

func (e *askEnv) set(id string, f func(*TaskRecord)) {
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	f(e.st.taskByIDLocked(id))
}

// run ends the turn of a round with this reply, as the worker does.
func (e *askEnv) run(t *testing.T, round int, reply string) *TaskRecord {
	t.Helper()
	c := e.card(round)
	if c == nil {
		t.Fatalf("round %d has no card; the log says %v", round, e.logs)
	}
	e.stored(c, reply)
	e.rv.afterRun(context.Background(), *e.card(round), reply)
	return e.card(round)
}

func (e *askEnv) stored(c *TaskRecord, reply string) {
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	e.st.taskByIDLocked(c.ID).Status = StatusReview
	run := runIDFor(c.ID, 1)
	e.st.runs = append(e.st.runs, TaskRunRecord{ID: run, TaskID: c.ID, DeskID: "p-1", Attempt: 1, Status: RunStatusExited, StartedAt: 1000, EndedAt: 1060})
	e.st.recordHandoff(ArtifactRecord{ID: run + "-reply", Kind: ArtifactReply, TaskID: c.ID, DeskID: "p-1", RunID: run, Attempt: 1, Body: reply})
}

const (
	replyMedium = "x\n```gaos-pr-review\nseverity: medium\nbody: |\n  1. a.go:1 — the loop never ends (medium). Reason: no bound.\n```\n"
	replyHigh   = "x\n```gaos-pr-review\nseverity: high\nbody: |\n  1. a.go:1 — the loop never ends (high). Reason: no bound.\n```\n"
	replyClean  = "x\n```gaos-recheck\nP1 fixed\n```\n```gaos-pr-review\nseverity: none\nbody: |\n  Nothing to report.\n```\n"
)

// blocked is a pull request whose first review requested changes.
func blocked(t *testing.T, reply string) *askEnv {
	t.Helper()
	e := newAskEnv(t)
	e.event(prTypeOpened, "")
	e.run(t, 1, reply)
	if len(e.kinds) != 1 || e.kinds[0] != ghEventRequestChanges {
		t.Fatalf("the first review was posted as %v; the log says %v", e.kinds, e.logs)
	}
	return e
}

// again is blocked, then fixed, with round 2 asked for by an account.
func again(t *testing.T, reply, login string) *askEnv {
	t.Helper()
	e := blocked(t, reply)
	e.push(2)
	e.ask(login, LabelReReview1)
	e.event(prTypeLabeled, LabelReReview1)
	if e.card(2) == nil {
		t.Fatalf("round 2 was not planned: %v", e.logs)
	}
	return e
}

// ---------------------------------------------------------------- the labels

// TC-1399 (D-158): one closed list, the same in the script, and a sentence for every label a page explains.
func TestTheAILabelList(t *testing.T) {
	want := "ai-assisted ai-unit-test-worker ai-automation-worker ai-initial-review #1-re-review #2-re-review big-pull-request huge-pull-request"
	var names []string
	for _, l := range aiLabels {
		names = append(names, l.Name)
		if len(l.Color) != 6 || l.Text == "" || l.Group == "" || len(l.Text) > 100 {
			t.Errorf("%s is incomplete, or too long for GitHub: %+v", l.Name, l)
		}
		if l.Developer != strings.HasPrefix(l.Name, "#") {
			t.Errorf("%s: who adds it is wrong", l.Name)
		}
	}
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("the labels are %q, want %q", got, want)
	}
	if got := strings.Join(aiLabelNames("#2-RE-REVIEW", "customer-secret", "AI-Assisted"), " "); got != "ai-assisted #2-re-review" {
		t.Errorf("the names kept are %q", got)
	}
	script, err := os.ReadFile("../deploy/setup-ai-labels.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range aiLabels {
		if line := l.Name + "|" + l.Color + "|" + l.Text; !strings.Contains(string(script), line) {
			t.Errorf("setup-ai-labels.sh lacks %q", line)
		}
	}
}

// TC-1400 (D-158): a missing label is created with its look, one that exists is left alone, and no other name
// and no developer's label is ever written.
func TestAILabelsAreCreatedWhenMissing(t *testing.T) {
	e := newAskEnv(t)
	e.labels[LabelAIAssisted] = map[string]string{"color": "abcdef"}
	if err := e.gh.addAILabels(t.Context(), "loop", "laundry-api", 42, []string{LabelAIInitialReview}); err != nil {
		t.Fatal(err)
	}
	if len(e.labels) != 8 || e.labels[LabelReReview1]["color"] != "fbca04" || e.labels[LabelReReview1]["text"] == "" {
		t.Fatalf("the repository's labels are %v", e.labels)
	}
	if e.labels[LabelAIAssisted]["color"] != "abcdef" {
		t.Error("a label that existed was changed")
	}
	if e.count("GET labels/%231-re-review") != 1 {
		t.Errorf("the # of a label was not escaped: %v", e.calls)
	}
	reads := e.count("GET labels/")
	if err := e.gh.addAILabels(t.Context(), "loop", "laundry-api", 42, []string{LabelAIInitialReview}); err != nil || e.count("GET labels/") != reads {
		t.Errorf("the second write read the labels again (%v)", err)
	}
	for _, name := range []string{"bug", LabelReReview1, LabelReReview2} {
		writes := len(e.calls)
		if err := e.gh.addAILabels(t.Context(), "loop", "laundry-api", 42, []string{name}); err == nil || len(e.calls) != writes {
			t.Errorf("%s was not refused", name)
		}
	}
}

// TC-1401 (D-158): the label comes before the diff is read, and a refused one stops no review and is not tried
// again for an hour.
func TestTheFirstReviewIsLabelled(t *testing.T) {
	e := newAskEnv(t)
	e.event(prTypeOpened, "")
	label, files := slices.Index(e.calls, "POST issues/42/labels"), slices.Index(e.calls, "GET pulls/42/files")
	for i, c := range e.calls { // the last read of the files is the context's
		if c == "GET pulls/42/files" {
			files = i
		}
	}
	if label < 0 || files < label {
		t.Fatalf("the label was not added before the context: %v", e.calls)
	}
	if r := e.row(); strings.Join(r.Labels, ",") != LabelAIInitialReview || strings.Join(r.LabelsSeen, ",") != LabelAIInitialReview || r.CheckedAt != 0 {
		t.Errorf("the row keeps %v, seen %v, checked %d", r.Labels, r.LabelsSeen, r.CheckedAt)
	}

	e = newAskEnv(t)
	e.fail["POST issues/42/labels"] = 403
	e.event(prTypeOpened, "")
	if e.card(1) == nil {
		t.Fatal("a refused label stopped the review")
	}
	if _, ok := e.flow.ctx.get(e.card(1).DedupKey); !ok {
		t.Error("a refused label stopped the review's context")
	}
	e.pass()
	e.pass()
	if n := e.count("POST issues/42/labels"); n != 1 {
		t.Errorf("the label was tried %d times within an hour", n)
	}
	said := 0
	for _, l := range e.logs {
		if strings.Contains(l, "a label could not be written") {
			said++
		}
	}
	if said != 1 || len(e.row().LabelsSeen) != 0 {
		t.Errorf("logged %d times, seen %v", said, e.row().LabelsSeen)
	}
	e.now = e.now.Add(2 * time.Hour)
	e.fail = map[string]int{}
	e.pass()
	if !slices.Contains(e.row().LabelsSeen, LabelAIInitialReview) {
		t.Error("the poll did not repair the label after the hour")
	}
}

// TC-1402 (D-158): a pull request of a worker names it, on GitHub only.
func TestAWorkersPullRequestIsLabelled(t *testing.T) {
	unit, lint := Defect{Kind: DefectKindUnit}, Defect{Kind: DefectKindReview}
	if got := strings.Join(fixLabelsOf(unit, "loop", "laundry-api"), " "); got != "ai-assisted defect-auto-fix ai-unit-test-worker" {
		t.Errorf("a unit fix gets %q", got)
	}
	if got := strings.Join(fixLabelsOf(lint, "loop", "laundry-api"), " "); got != "ai-assisted defect-auto-fix" {
		t.Errorf("another fix gets %q", got)
	}
	if len(fixPRLabels) != 2 {
		t.Errorf("the shared list was changed: %v", fixPRLabels)
	}
	t.Setenv("GAOS_GITLAB_HOST", "git.example.test")
	if got := fixLabelsOf(unit, "git.example.test/group", "api"); forgeOf("git.example.test/group", "api") == forgeGitLab && len(got) != 2 {
		t.Errorf("a GitLab fix gets %v", got)
	}
}

// TC-1403 (D-158): the poll adds a label that was never there, once, and never one a person took off.
func TestThePollRepairsALabel(t *testing.T) {
	e := newAskEnv(t)
	e.event(prTypeOpened, "")
	e.mu.Lock()
	e.pr.Labels = nil // a person takes it off, before the first poll
	e.mu.Unlock()
	e.pass()
	if n := e.count("POST issues/42/labels"); n != 1 || len(e.row().Labels) != 0 {
		t.Errorf("a label a person took off was put back (%d writes, %v)", n, e.row().Labels)
	}

	e = newAskEnv(t)
	e.event(prTypeOpened, "")
	e.st.mu.Lock() // a row from before this release
	r := e.st.pullRequests[pullRequestKey("p-1", "loop/laundry-api", 42)]
	r.Labels, r.LabelsSeen = nil, nil
	e.st.pullRequests[r.Key] = r
	e.st.mu.Unlock()
	e.pr.Labels = nil
	e.pass()
	e.pass()
	if n := e.count("POST issues/42/labels"); n != 2 {
		t.Errorf("%d label writes, want the first and one repair", n)
	}
	if slices.Contains(e.row().LabelsSeen, LabelAIAssisted) {
		t.Error("the poll added ai-assisted")
	}

	e = newAskEnv(t)
	e.event(prTypeOpened, "")
	e.set(e.card(1).ID, func(c *TaskRecord) { c.Status = StatusCanceled })
	e.st.mu.Lock()
	r = e.st.pullRequests[r.Key]
	r.Labels, r.LabelsSeen = nil, nil
	e.st.pullRequests[r.Key] = r
	e.st.mu.Unlock()
	e.pr.Labels = nil
	e.pass()
	if n := e.count("POST issues/42/labels"); n != 1 {
		t.Error("a pull request whose review was canceled was labelled as reviewed")
	}
}

// TC-1404 (D-158): only listed names are stored, a forge without labels changes nothing, and the database keeps
// both lists.
func TestOnlyListedLabelsAreStored(t *testing.T) {
	e := newAskEnv(t)
	e.event(prTypeOpened, "")
	e.label("acme-migration-secret", "#1-RE-REVIEW")
	e.pass()
	r := e.row()
	if got := strings.Join(r.Labels, ","); got != "ai-initial-review,#1-re-review" {
		t.Fatalf("the row keeps %q", got)
	}
	if _, err := e.st.AdvancePullRequest(t.Context(), "p-1", r.Key, PRFields{State: PRStateOpen, CheckedAt: 9}); err != nil {
		t.Fatal(err)
	}
	if got := e.row(); len(got.Labels) != 2 || got.CheckedAt != 9 {
		t.Errorf("a read without labels left %v", got.Labels)
	}
	if _, err := e.st.NoteAddedLabels(t.Context(), "p-1", r.Key, []string{LabelAIAutomationWorker, "bug"}); err != nil {
		t.Fatal(err)
	}
	if got := e.row(); len(got.Labels) != 3 || got.CheckedAt != 9 {
		t.Errorf("after an added label: %v, checked %d", got.Labels, got.CheckedAt)
	}
	if _, err := (readOnly{e.st}).NoteAddedLabels(t.Context(), "p-1", r.Key, []string{LabelAIAssisted}); err == nil {
		t.Error("a replay wrote a label")
	}
	sql := schemaSQL(t)["33-pr-labels.sql"]
	for _, p := range []string{"labels", "labelsSeen"} {
		if !strings.Contains(sql, "PullRequest."+p+" IF NOT EXISTS") {
			t.Errorf("the schema lacks %s", p)
		}
	}
}

// TC-1421 (D-158): the script prints first, creates only what is missing, and only with --apply.
func TestTheLabelScriptCreatesOnlyWhatIsMissing(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	fake := "#!/bin/sh\ncase \"$1 $2\" in\n'label list') [ \"$4\" = acme/closed ] && exit 1; printf 'bug\\nAI-Assisted\\n#1-re-review\\n';;\n" +
		"'label create') echo \"$3 $5\" >> '" + log + "';;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{"../deploy/setup-ai-labels.sh"}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	out, err := run("acme/api")
	if _, made := os.Stat(log); err != nil || made == nil || strings.Count(out, "would create") != 6 || !strings.Contains(out, "Nothing was changed") {
		t.Fatalf("without --apply (%v): %s", err, out)
	}
	if out, err = run("acme/api", "--apply"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, _ := os.ReadFile(log)
	if got := strings.TrimSpace(string(b)); got != "ai-unit-test-worker acme/api\nai-automation-worker acme/api\nai-initial-review acme/api\n#2-re-review acme/api\nbig-pull-request acme/api\nhuge-pull-request acme/api" {
		t.Errorf("it created:\n%s", got)
	}
	if out, err = run("acme/closed", "acme/api", "--apply"); err == nil || !strings.Contains(out, "created       acme/api") {
		t.Errorf("a repository that cannot be read must fail the run and not stop it (%v): %s", err, out)
	}
	for _, bad := range [][]string{{}, {"api"}, {"acme/api", "--force"}} {
		if _, err := run(bad...); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}
