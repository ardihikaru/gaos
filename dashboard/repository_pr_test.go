package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// prEnv is a repository card in Review whose checkout holds one new test file, over a fake GitHub, a
// fake worker and a fake database.
type prEnv struct {
	*repositoryPRs
	gh   *fakeIssueGH
	wk   *fakeCheckout
	db   *fakeGraph
	s    *MemStore
	desk string
}

const (
	prCard      = "repo-task-1"
	prCardTitle = "Unit tests for GetAgeCategory"
	prRef       = "gaos/issue-7-unit-tests-for-getagecategory"
)

func newPREnv(t *testing.T) *prEnv {
	t.Helper()
	wait := issuePRBranchWait
	issuePRBranchWait = time.Millisecond
	t.Cleanup(func() { issuePRBranchWait = wait })
	e := &prEnv{db: &fakeGraph{}, gh: newFakeIssueGH(map[string]string{"age.go": "package age\n"})}
	arc, ms, desk := arcadeOver(t, e.db.handler)
	e.s, e.desk, e.wk = ms, desk, e.gh.checkout()
	e.wk.put("age_test.go", "package age\n")
	batch := strings.Repeat("ab", 16)
	ms.mu.Lock()
	m := ms.masterPtr(desk)
	m.Repos = append(m.Repos, "o/r")
	ms.tasks = append(ms.tasks, TaskRecord{ID: prCard, Title: prCardTitle, DeskID: desk, DedupKey: repositoryTaskPrefix + batch + "/o/r", Status: StatusReview})
	ms.runs = append(ms.runs, TaskRunRecord{ID: "rr-1", TaskID: prCard, DeskID: desk, Attempt: 1, Provider: "claude-ardi", Status: "SUCCEEDED"})
	ms.repositoryBatches = map[string]repositoryTaskBatch{batch: {ID: batch, Product: desk, Title: prCardTitle, Entries: []repositoryTaskEntry{{
		repositoryTaskTarget: repositoryTaskTarget{"o/r", "develop"}, Card: prCard, Commit: fakePinned, State: "published", Issue: 7}}}}
	ms.mu.Unlock()
	e.repositoryPRs = &repositoryPRs{store: arc, gh: e.gh.writer(t), allowed: map[string]bool{"o/r": true}, reviewer: "octo-reviewer", worker: e.wk, tenant: "t"}
	t.Cleanup(e.wg.Wait)
	return e
}

func (e *prEnv) card(t *testing.T) repositoryCard {
	t.Helper()
	c, ok := e.store.repositoryCard(e.desk, prCard)
	if !ok {
		t.Fatal("the repository card is gone")
	}
	return c
}

// seen is the digest that the sheet would send now.
func (e *prEnv) seen(t *testing.T) string {
	t.Helper()
	c := e.card(t)
	if pr := c.Entry.PR; pr != nil && pr.Commit != "" && pr.Attempt == c.Attempt {
		return pr.Digest
	}
	got, err := prepareRepositoryChange(t.Context(), e.wk, e.repositoryPRs.gh, e.place(c), "o/r", "develop")
	if err != nil {
		t.Fatal(err)
	}
	return got.Digest
}

// click clicks and waits for the work; it returns the record.
func (e *prEnv) click(t *testing.T) repositoryPR {
	t.Helper()
	if err := e.claim(t.Context(), e.card(t), e.seen(t), "op"); err != nil {
		t.Fatalf("the click was refused: %v", err)
	}
	e.wg.Wait()
	return *e.card(t).Entry.PR
}

func (e *prEnv) edit(f func(task *TaskRecord, batch *repositoryTaskEntry)) {
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	for id, b := range e.s.repositoryBatches {
		b = b.clone()
		f(e.s.taskByIDLocked(prCard), &b.Entries[0])
		e.s.repositoryBatches[id] = b
	}
}

// rerun is the card's next attempt, back in Review with other files.
func (e *prEnv) rerun(attempt int) {
	e.s.mu.Lock()
	e.s.runs = append(e.s.runs, TaskRunRecord{ID: "rr-" + itoa(attempt), TaskID: prCard, DeskID: e.desk, Attempt: attempt, Provider: "claude-ardi", Status: "SUCCEEDED"})
	e.s.mu.Unlock()
	e.wk.mu.Lock()
	e.wk.put("age_test.go", "package age // "+itoa(attempt)+"\n")
	e.wk.mu.Unlock()
}

func (e *prEnv) heal() {
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	e.gh.fail, e.gh.lose, e.gh.on = map[string]int{}, map[string]bool{}, nil
}

const prAllWrites = "git/trees git/commits graphql pulls issues/100/labels issues/7/labels pulls/100/requested_reviewers"

// TC-1366.
func TestAClickOpensOnePullRequest(t *testing.T) {
	e := newPREnv(t)
	pr := e.click(t)
	if pr.State != repoPROpen || pr.Step != "" || pr.Number != 100 || pr.Branch != prRef || pr.Link != "linked" ||
		pr.Author != "octo-writer" || pr.Reviewer != "octo-reviewer" || pr.By != "op" || pr.Attempt != 1 || len(pr.Files) != 1 {
		t.Fatalf("the record after a click is %+v", pr)
	}
	if got := e.gh.writes(); got != prAllWrites {
		t.Fatalf("the writes were %q, want %q", got, prAllWrites)
	}
	in := e.gh.bodies["POST pulls"]
	if in["draft"] != false || in["base"] != "develop" || in["head"] != prRef || in["title"] != prCardTitle {
		t.Fatalf("the pull request was sent as %v", in)
	}
	if e.gh.refs[prRef] != pr.Commit || strings.Join(e.gh.asked[100], ",") != "octo-reviewer" {
		t.Fatalf("branch at %q (commit %q), reviewers %v", e.gh.refs[prRef], pr.Commit, e.gh.asked[100])
	}
	if e.gh.refs["develop"] != fakePinned || e.gh.refs["main"] != fakeHead {
		t.Fatal("a click moved a branch that is not ours")
	}
	if st := taskStatusOf(e.s, prCard); st != StatusReview {
		t.Fatalf("the card is in %s; it stays in Review", st)
	}
	e.s.mu.RLock()
	last := e.s.events[len(e.s.events)-1]
	e.s.mu.RUnlock()
	if last.Type != RepositoryIssueState || last.Payload.Rule != "pr-open" || last.Payload.Version != 100 || last.Payload.Actor != "op" ||
		!strings.Contains(last.Text, pr.Commit[:7]) || !strings.Contains(last.Text, pr.Digest[:12]) {
		t.Fatalf("the timeline event is %+v; it must say who published what", last)
	}
	if err := e.claim(t.Context(), e.card(t), pr.Digest, "op"); !errors.Is(err, ErrRejected) {
		t.Fatalf("a click after an open pull request gave %v", err)
	}
}

// TC-1367.
func TestTwoClicksOpenOnePullRequest(t *testing.T) {
	e := newPREnv(t)
	c, seen := e.card(t), e.seen(t)
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = e.claim(t.Context(), c, seen, "op") }()
	}
	wg.Wait()
	e.wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else if !errors.Is(err, errRepoPRBusy) {
			t.Errorf("a losing click gave %v", err)
		}
	}
	if won != 1 || e.gh.writes() != prAllWrites {
		t.Fatalf("%d clicks won and GitHub got %q", won, e.gh.writes())
	}

	// GAOS stopped after the commit was stored.
	e = newPREnv(t)
	e.gh.fail["POST graphql"], e.gh.fail["POST git/refs"] = 403, 403
	e.click(t)
	e.heal()
	set := func(at int64) {
		e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) {
			pr := *b.PR
			pr.State, pr.Fail, pr.At = repoPRWorking, "", at
			b.PR = &pr
		})
	}
	set(time.Now().Unix())
	if err := e.claim(t.Context(), e.card(t), e.seen(t), "op"); !errors.Is(err, errRepoPRBusy) {
		t.Fatalf("a click during the work gave %v", err)
	}
	set(time.Now().Unix() - repoPRStale)
	if got := e.card(t).Entry.PR.reason(); got != "interrupted" {
		t.Fatalf("an old working record reads as %q", got)
	}
	if pr := e.click(t); pr.Number != 100 || e.gh.count("POST git/commits") != 1 {
		t.Fatalf("after a restart: %+v with %d commits", pr, e.gh.count("POST git/commits"))
	}
}

// TC-1368.
func TestTryAgainContinues(t *testing.T) {
	const asks = "POST pulls/100/requested_reviewers"
	for _, c := range []struct {
		name, call, step, code string
		status                 int // 0: the answer is lost after the work
	}{
		{"tree", "POST git/trees", stepCommit, "token-refused", 403},
		{"commit", "POST git/commits", stepCommit, "no-answer", 502},
		{"branch lookup", "GET git/ref/heads/" + prRef, stepBranch, "no-answer", 500},
		{"pull", "POST pulls", stepPull, "token-refused", 403},
		{"pull lost", "POST pulls", stepPull, "no-answer", 0},
		{"reviewer", asks, stepReviewer, "reviewer-refused", 422},
		{"token", "POST git/trees", stepCommit, "token-invalid", 401},
		{"limit", "POST git/trees", stepCommit, "rate-limited", 429},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newPREnv(t)
			if c.status == 0 {
				e.gh.lose[c.call] = true
			} else {
				e.gh.fail[c.call] = c.status
			}
			pr := e.click(t)
			if pr.Step != c.step || pr.Fail != c.code {
				t.Fatalf("stopped at %q with %q, want %q with %q", pr.Step, pr.Fail, c.step, c.code)
			}
			if (pr.State == repoPROpen) != (c.step == stepReviewer) {
				t.Fatalf("the state is %q at step %q", pr.State, pr.Step)
			}
			e.heal()
			commits := e.gh.count("POST git/commits")
			pr = e.click(t)
			if pr.State != repoPROpen || pr.Step != "" || pr.Number != 100 || len(e.gh.pulls) != 1 {
				t.Fatalf("the second try ended as %+v with %d pull requests", pr, len(e.gh.pulls))
			}
			if c.step != stepCommit && e.gh.count("POST git/commits") != commits {
				t.Fatal("the second try made the commit again")
			}
		})
	}

	t.Run("the linked branch is lost, but there", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.lose["POST graphql"] = true
		if pr := e.click(t); pr.Number != 100 || pr.Link != "unknown" || e.gh.count("POST git/refs") != 0 {
			t.Fatalf("got %+v", pr)
		}
	})
	t.Run("GitHub refuses the link", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.linkR = "refuse"
		if pr := e.click(t); pr.Number != 100 || pr.Link != "refused" || e.gh.refs[prRef] != pr.Commit {
			t.Fatalf("got %+v", pr)
		}
	})

	t.Run("a record that cannot be stored", func(t *testing.T) {
		e := newPREnv(t)
		c, seen := e.card(t), e.seen(t)
		e.db.failCommit = true
		if err := e.claim(t.Context(), c, seen, "op"); err == nil || errors.Is(err, ErrRejected) {
			t.Fatalf("an unstored click gave %v", err)
		}
		e.wg.Wait()
		if w := e.gh.writes(); w != "" {
			t.Fatalf("GitHub got %q for a click that was not stored", w)
		}
		e.db.failCommit = false
		// The database goes away once the commit exists: no branch may follow.
		e.gh.on = func(call string) {
			if call == "POST git/commits" {
				e.db.mu.Lock()
				e.db.failCommit = true
				e.db.mu.Unlock()
			}
		}
		if err := e.claim(t.Context(), c, seen, "op"); err != nil {
			t.Fatal(err)
		}
		e.wg.Wait()
		if w := e.gh.writes(); w != "git/trees git/commits" {
			t.Fatalf("GitHub got %q after a failed store", w)
		}
	})

	// What changes between two tries stops the second one before it writes.
	stop := map[string]func(e *prEnv){
		"withdrawn": func(e *prEnv) { delete(e.allowed, "o/r") },
		"unlinked":  func(e *prEnv) { e.s.mu.Lock(); e.s.masterPtr(e.desk).Repos = nil; e.s.mu.Unlock() },
		"moved":     func(e *prEnv) { e.edit(func(task *TaskRecord, _ *repositoryTaskEntry) { task.Status = StatusDone }) },
		"running": func(e *prEnv) {
			e.s.mu.Lock()
			e.s.runs = append(e.s.runs, TaskRunRecord{ID: "x", TaskID: prCard, DeskID: e.desk, Attempt: 1, Status: RunStatusRunning})
			e.s.mu.Unlock()
		},
		"CI":     func(e *prEnv) { e.gh.put(fakeHead, ".github/workflows/ci.yml", "100644", "on: push") },
		"public": func(e *prEnv) { e.gh.private = false },
	}
	for name, change := range stop {
		t.Run(name, func(t *testing.T) {
			e := newPREnv(t)
			e.gh.fail["POST pulls"] = 502
			e.click(t)
			e.heal()
			before := e.gh.writes()
			seen := e.seen(t)
			change(e)
			err := e.claim(t.Context(), e.card(t), seen, "op")
			e.wg.Wait()
			if e.gh.writes() != before {
				t.Fatalf("GitHub got %q more", strings.TrimPrefix(e.gh.writes(), before))
			}
			if pr := e.card(t).Entry.PR; err == nil && pr.Fail != "change-refused" {
				t.Fatalf("the try ended with %q", pr.Fail)
			}
		})
	}

	t.Run("withdrawn while the pull request is opened", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.on = func(call string) {
			if call == "POST pulls" {
				e.edit(func(task *TaskRecord, b *repositoryTaskEntry) { b.State = "withdrawn" })
			}
		}
		if pr := e.click(t); pr.Number != 100 || pr.Fail != "not-allowed-now" || len(e.gh.asked) != 0 {
			t.Fatalf("got %+v, asked %v; what exists on GitHub must be recorded", pr, e.gh.asked)
		}
	})
	t.Run("the review alone, on a Done card", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.fail[asks] = 422
		e.click(t)
		e.heal()
		e.edit(func(task *TaskRecord, _ *repositoryTaskEntry) { task.Status = StatusDone })
		if pr := e.click(t); pr.Step != "" || strings.Join(e.gh.asked[100], ",") != "octo-reviewer" {
			t.Fatalf("got %+v, asked %v", pr, e.gh.asked)
		}
	})
	t.Run("a lost record finds the open pull request", func(t *testing.T) {
		e := newPREnv(t)
		first := e.click(t)
		e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) { b.PR = nil })
		if pr := e.click(t); pr.Number != 100 || pr.Commit != first.Commit || pr.Attempt != 0 || pr.Link != "unknown" || len(e.gh.pulls) != 1 {
			t.Fatalf("got %+v with %d pull requests", pr, len(e.gh.pulls))
		}
	})
	t.Run("a rework before a pull request", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.fail["POST pulls"] = 502
		first := e.click(t)
		e.heal()
		e.rerun(2)
		pr := e.click(t)
		if pr.Branch != prRef+"-r2" || pr.Round != 2 || pr.Attempt != 2 || pr.Commit == first.Commit || pr.Number != 100 {
			t.Fatalf("got %+v", pr)
		}
		if e.gh.refs[prRef] != first.Commit {
			t.Fatal("the earlier branch was moved")
		}
	})
	t.Run("a rework finds the open pull request", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.lose["POST pulls"] = true
		first := e.click(t)
		e.heal()
		e.rerun(2)
		if pr := e.click(t); pr.Number != 100 || pr.Attempt != 1 || pr.Commit != first.Commit || len(e.gh.pulls) != 1 {
			t.Fatalf("got %+v with %d pull requests", pr, len(e.gh.pulls))
		}
	})
	for _, reviewed := range []bool{true, false} {
		t.Run("closed and run again", func(t *testing.T) {
			e := newPREnv(t)
			if !reviewed {
				e.gh.fail[asks] = 422
			}
			e.click(t)
			e.heal()
			e.gh.pulls[0].State = "closed"
			if err := e.claim(t.Context(), e.card(t), e.seen(t), "op"); !errors.Is(err, ErrRejected) {
				t.Fatalf("a click on a closed one without a new run gave %v", err)
			}
			e.rerun(2)
			if pr := e.click(t); pr.Number != 101 || pr.Branch != prRef+"-r2" {
				t.Fatalf("got %+v", pr)
			}
		})
	}
	t.Run("too many rounds", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.fail["POST pulls"] = 502
		for n := 1; n <= repoPRMaxRounds; n++ {
			if pr := e.click(t); pr.Round != n {
				t.Fatalf("attempt %d is round %d", n, pr.Round)
			}
			e.rerun(n + 1)
		}
		if err := e.claim(t.Context(), e.card(t), e.seen(t), "op"); !errors.Is(err, ErrRejected) {
			t.Fatalf("round 6 gave %v", err)
		}
	})
	t.Run("other files than those shown", func(t *testing.T) {
		e := newPREnv(t)
		seen := e.seen(t)
		e.wk.put("other.go", "package age\n")
		if err := e.claim(t.Context(), e.card(t), seen, "op"); err != nil {
			t.Fatal(err)
		}
		e.wg.Wait()
		if pr := e.card(t).Entry.PR; pr.Fail != "files-changed" || e.gh.writes() != "" {
			t.Fatalf("got %+v and writes %q", pr, e.gh.writes())
		}
	})
}

// TC-1369.
func TestABranchThatIsNotOursIsLeftAlone(t *testing.T) {
	e := newPREnv(t)
	e.gh.refs[prRef] = fakeHead
	if pr := e.click(t); pr.Fail != "branch-taken" || pr.Number != 0 || e.gh.refs[prRef] != fakeHead {
		t.Fatalf("got %+v, the branch is at %s", pr, e.gh.refs[prRef])
	}
	e = newPREnv(t)
	e.gh.bend = true
	if pr := e.click(t); pr.Fail != "tree-differs" || e.gh.writes() != "git/trees" {
		t.Fatalf("a different tree gave %+v and writes %q", pr, e.gh.writes())
	}
	e = newPREnv(t)
	e.gh.linkR = "null"
	if pr := e.click(t); pr.Link != "refused" || pr.Number != 100 {
		t.Fatalf("an answer without a branch gave %+v", pr)
	}

	e = newPREnv(t)
	plan := branchPlan{Repo: "o/r", Commit: fakeHead, Source: "gaos/issue-7-source", Issue: 7}
	e.gh.def = "gaos/issue-7-default"
	for _, name := range []string{"main", "gaos/fix-1", "gaos/issue-7-source", "gaos/issue-7-default", "gaos/issue-7..x"} {
		plan.Name = name
		if _, err := e.repositoryPRs.gh.makeBranch(t.Context(), plan); err == nil {
			t.Errorf("the branch %q was accepted", name)
		}
	}
	if _, err := e.repositoryPRs.gh.openPull(t.Context(), "o/r", "t", "main", "develop", ""); err == nil {
		t.Error("a pull request from a branch that is not ours was accepted")
	}
	if w := e.gh.writes(); w != "" {
		t.Fatalf("GitHub got %q", w)
	}
}

// joining tells when changeReads.get waits for a read: it asks for Done only once it has one.
type joining struct {
	context.Context
	once   sync.Once
	joined chan struct{}
}

func (j *joining) Done() <-chan struct{} {
	j.once.Do(func() { close(j.joined) })
	return j.Context.Done()
}

// TC-1374, the kept reads. Each step waits for what the one before it caused, never for a while.
func TestReadsOfOneCardAreShared(t *testing.T) {
	var r changeReads
	var mu sync.Mutex
	var reads []string // the card of each read, in the order they began
	open := make(chan struct{})
	got := make(chan string, 4)
	ask := func(key string, click bool) { // returns once the request waits for its read
		ctx, gate := &joining{Context: t.Context(), joined: make(chan struct{})}, open
		go func() {
			c, _ := r.get(ctx, key, click, false, func(context.Context) (repositoryChange, error) {
				mu.Lock()
				reads = append(reads, key)
				n := len(reads)
				mu.Unlock()
				<-gate
				return repositoryChange{Digest: itoa(n)}, nil
			})
			got <- c.Digest
		}()
		<-ctx.joined
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s did not happen", what)
			}
		}
	}
	began := func(want string) {
		t.Helper()
		have := ""
		until("a read", func() bool {
			mu.Lock()
			defer mu.Unlock()
			have = strings.Join(reads, " ")
			return len(have) >= len(want)
		})
		if have != want {
			t.Fatalf("the reads began as %q, want %q", have, want)
		}
	}
	ask("a", false)
	began("a")
	ask("a", false)
	ask("a", true)
	began("a")
	close(open)
	all := map[string]int{}
	for i := 0; i < 3; i++ {
		all[<-got]++
	}
	if all["1"] != 2 || all["2"] != 1 {
		t.Fatalf("the answers were %v; two readers share one read, and a click reads anew", all)
	}
	ask("a", false)
	if d := <-got; d != "2" {
		t.Fatalf("a kept result gave %q", d)
	}

	// Two at once; a click passes the reads that wait, before and after it. Only one place is freed:
	// with two, the click and a reader would begin together and their order would say nothing.
	open = make(chan struct{})
	ask("b", false)
	began("a a b")
	ask("c", false)
	began("a a b c")
	ask("d", false)
	ask("e", true)
	until("a waiting click", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.clicks == 1
	})
	ask("f", false)
	began("a a b c")
	open <- struct{}{}
	began("a a b c e")
	close(open)
	for i := 0; i < 5; i++ {
		<-got
	}
}

// TC-1371.
func TestThePullRequestBodyUsesTheTemplate(t *testing.T) {
	files := []repositoryPRFile{{Kind: changeNew, Path: "a_test.go"}, {Kind: changeDeleted, Path: "b.go"}}
	id := repositoryPRBody("## Deskripsi\n(masukkan di sini)\n\n## Cek\n- [ ] Tes lulus\n", true, 251, files)
	want := "## Deskripsi\n\nCloses #251\n\nPerubahan ini dibuat oleh agen AI dari issue #251. GAOS tidak melakukan build dan tidak menjalankan tesnya.\n\n- `a_test.go` (baru)\n- `b.go` (dihapus)\n\n## Cek\n- [ ] Tes lulus\n"
	if id != want {
		t.Fatalf("the Indonesian body is\n%q, want\n%q", id, want)
	}
	en := repositoryPRBody("intro\n### Description of the change\nkeep (this) line\n- [ ] Tested\n", false, 9, files)
	if !strings.HasPrefix(en, "intro\n### Description of the change\n\nRefs #9\n\nAn AI agent made this change") || !strings.Contains(en, "\nkeep (this) line\n- [ ] Tested\n") {
		t.Fatalf("the English body is\n%s", en)
	}
	if top := repositoryPRBody("## Checks\n- [ ] Tested\n", true, 9, files); !strings.HasPrefix(top, "Closes #9\n") || !strings.HasSuffix(top, "## Checks\n- [ ] Tested\n") {
		t.Fatalf("without a description heading the body is\n%s", top)
	}
	plain := repositoryPRBody("", true, 9, files)
	for _, b := range []string{id, en, plain} {
		if strings.Contains(strings.ToLower(b), "[x]") || strings.Contains(b, "Generated with") {
			t.Fatalf("a body vouches for a box or advertises a tool:\n%s", b)
		}
	}
	for _, place := range []string{".github/PULL_REQUEST_TEMPLATE.md", "Pull_Request_Template.md", "docs/pull_request_template.md"} {
		if _, ok := templateNode(map[string]ghTreeNode{place: {"100644", "blob", "x", 9}}); !ok {
			t.Errorf("%s is not taken as the template", place)
		}
	}
	if _, ok := templateNode(map[string]ghTreeNode{templatePlaces[0]: {"100644", "blob", "x", templateMaxBytes + 1}}); ok {
		t.Error("a template over 32 KiB is used")
	}
	if got := repositoryPRTitle("[skip ci] @all fix #12 GH-3 https://x.y"); got != "(skip ci) @ all fix # 12 GH 3 https: //x.y" {
		t.Errorf("a hostile title became %q", got)
	}
	for title, want := range map[string]string{prCardTitle: prRef, "単体テスト": "gaos/issue-7", strings.Repeat("a", 39) + " bcd": "gaos/issue-7-" + strings.Repeat("a", 39)} {
		if got := repositoryPRBranch(7, title, 1); got != want {
			t.Errorf("the branch of %q is %q, want %q", title, got, want)
		}
	}

	// The template and the word come from the repository.
	e := newPREnv(t)
	e.gh.put(fakePinned, ".github/PULL_REQUEST_TEMPLATE.md", "100644", "# Description\n")
	e.wk.files[".github/PULL_REQUEST_TEMPLATE.md"] = e.gh.checkout().files[".github/PULL_REQUEST_TEMPLATE.md"]
	e.click(t)
	if b, _ := e.gh.bodies["POST pulls"]["body"].(string); !strings.HasPrefix(b, "# Description\n\nRefs #7\n") {
		t.Fatalf("the body sent is %q", b)
	}
}
