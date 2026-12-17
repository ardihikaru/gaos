package main

// The policy-sync worker (docs/designs/policy-sync-worker.md): a policy-event card is real work, and
// the work is deterministic, so a worker does it and no model does. For one card it plans the change
// the card's stored governance delta makes to golang-coding-policy and to the documentation repository, gates the
// plan for parity, opens a pull request in each repository, merges it and deletes the branch, then
// closes the card DONE. A failure closes it FAILED with a closed reason, or requeues it for a bounded
// retry; a retry resumes where the last attempt stopped, because every step first looks at what is
// already there.
//
// labelsAllowDispatch keeps refusing source:policy: no scheduler, no unattended dispatch and no model
// turn ever starts this card. This file is its only consumer, it claims under the store lock the way
// apiClaimLocked does, and it honours the same switches (GAOS_API_AUTORUN_PRODUCTS, GAOS_API_AUTORUN_DAILY,
// GAOS_RUNNER not off).

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	// The rule words of the worker's moves and notes. TaskMoved carries them; the event catalog gains
	// no type (BR-05).
	rulePolicySync = "policy-sync"

	// BlockReason codes of a FAILED policy card: a closed set, none carries text from a forge.
	psBlockParity  = "policy-sync-parity"  // the plan or the parity gate refused the change
	psBlockDelta   = "policy-sync-delta"   // the card holds no readable delta
	psBlockForge   = "policy-sync-forge"   // a forge refused a request for good (auth, not found, conflict)
	psBlockRetries = "policy-sync-retries" // the transient failures outlasted the retry budget
	psBlockConfig  = "policy-sync-config"  // a token file is unreadable or a token kind is refused

	psLease      = 10 * 60         // seconds a claim holds the card before a crash recovery may take it
	psMaxRetries = 2               // transient failures requeued per round; the third failure is final
	psPassLimit  = 5 * time.Minute // plus psDeployMax when the deploy step is on
	psTick       = 15 * time.Second
)

// psBackoff is the wait before the nth retry, in seconds; tests shorten it.
var psBackoff = []int64{60, 300}

// psConfig is the worker's whole configuration. The worker is off unless every field but Branch is set.
type psConfig struct {
	GitHubRepo, GiteaURL, GiteaRepo string
	GiteaTokenFile, GitHubTokenFile string
	Branch                          string
	// The deploy step (policysync_deploy.go); off when DeployURL is empty.
	DeployURL, DeployTokenFile string
	DeployAllowPrivate         bool
}

func psConfigFromEnv() (psConfig, bool) {
	c := psConfig{
		GitHubRepo:      strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_GITHUB_REPO")),
		GiteaURL:        strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_GITEA_URL")),
		GiteaRepo:       strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_GITEA_REPO")),
		GiteaTokenFile:  strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_GITEA_TOKEN_FILE")),
		GitHubTokenFile: strings.TrimSpace(os.Getenv("GAOS_GITHUB_WRITE_TOKEN_FILE")),
		Branch:          envOr("GAOS_POLICY_SYNC_BRANCH", "main"),
	}
	c.Branch = strings.TrimSpace(c.Branch)
	psDeployFromEnv(&c)
	ok := c.GitHubRepo != "" && c.GiteaURL != "" && c.GiteaRepo != "" && c.GiteaTokenFile != "" && c.GitHubTokenFile != "" && c.Branch != ""
	return c, ok
}

// psOpenRepos builds the two forge clients, reading the token files now (every run, so a rotated
// token is picked up and no token outlives a pass). Tests replace it with in-memory repositories.
var psOpenRepos = defaultPSOpenRepos

func defaultPSOpenRepos(cfg psConfig) (gh, gitea psRepo, err error) {
	ghTok, err := psReadToken(cfg.GitHubTokenFile, "GAOS_GITHUB_WRITE_TOKEN_FILE")
	if err != nil {
		return nil, nil, &psPermanent{code: psBlockConfig, msg: err.Error()}
	}
	if ghTokenKind(ghTok) == tokenKindClassic && strings.TrimSpace(os.Getenv("GAOS_AUTOFIX_ALLOW_CLASSIC")) != "1" {
		return nil, nil, &psPermanent{code: psBlockConfig, msg: "the GitHub write token is a classic token (GAOS_AUTOFIX_ALLOW_CLASSIC)"}
	}
	giTok, err := psReadToken(cfg.GiteaTokenFile, "GAOS_POLICY_SYNC_GITEA_TOKEN_FILE")
	if err != nil {
		return nil, nil, &psPermanent{code: psBlockConfig, msg: err.Error()}
	}
	id := psIdentityFromEnv()
	g1, err := newPSGitHub("https://api.github.com", cfg.GitHubRepo, ghTok, id, false)
	if err != nil {
		return nil, nil, &psPermanent{code: psBlockConfig, msg: err.Error()}
	}
	g2, err := newPSGitea(cfg.GiteaURL, cfg.GiteaRepo, giTok, id, false)
	if err != nil {
		return nil, nil, &psPermanent{code: psBlockConfig, msg: err.Error()}
	}
	return g1, g2, nil
}

// psPermanent is a failure no retry can fix; code is the BlockReason the card closes with.
type psPermanent struct{ code, msg string }

func (e *psPermanent) Error() string { return e.msg }

// ---------------------------------------------------------------- the card's side (store)

// psOutcome is how one run ended.
type psOutcome struct {
	Kind string // "done", "retry", "failed"
	Code string // BlockReason when failed
	Text string // the event's text: closed phrases, repository names, PR numbers; never a token
}

// PolicySyncClaim takes the one eligible policy card, under the lock, or answers false. Eligible: a
// source:policy card with autoDispatch, on a product in GAOS_API_AUTORUN_PRODUCTS, while GAOS_RUNNER
// is not off, in PENDING, in READY once its retry backoff has passed, or in RUNNING with an expired
// lease (a crash); under the product's daily cap, which counts a card on its first claim only.
func (s *MemStore) policySyncClaim() (TaskRecord, Result, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if runnerMode() == RunnerOff {
		return TaskRecord{}, Result{}, false
	}
	listed := autorunProducts()
	if len(listed) == 0 {
		return TaskRecord{}, Result{}, false
	}
	now := autoFixNow()
	var pick *TaskRecord
	for i := range s.tasks {
		t := &s.tasks[i]
		if !hasLabel(t.Labels, LabelSourcePolicy) || !t.AutoDispatch || !listed[t.DeskID] || t.PolicyDelta == "" {
			continue
		}
		switch t.Status {
		case StatusPending:
		case StatusReady:
			if t.Retry > 0 && now < t.LastBeatAt+psBackoffFor(t.Retry) {
				continue
			}
		case StatusRunning:
			if t.LeaseUntil == 0 || t.LeaseUntil >= now {
				continue
			}
		default:
			continue
		}
		if t.AutoAt == 0 && s.autoCountLocked(t.DeskID, t.ID, now) >= autorunDaily() {
			continue
		}
		if pick == nil || t.APIAt < pick.APIAt || (t.APIAt == pick.APIAt && t.ID < pick.ID) {
			pick = t
		}
	}
	if pick == nil {
		return TaskRecord{}, Result{}, false
	}
	var ev []Event
	for _, to := range []string{StatusReady, StatusDispatched, StatusRunning} {
		if !psBefore(pick.Status, to) {
			continue
		}
		mv, ok := s.moveTaskLocked(pick.ID, to, rulePolicySync+":"+strings.ToLower(to))
		if !ok {
			return TaskRecord{}, Result{}, false
		}
		ev = append(ev, mv)
	}
	if pick.AutoAt == 0 {
		pick.AutoAt = now
	}
	pick.Attempt++
	pick.LeaseUntil = now + psLease
	pick.LastBeatAt = now
	pick.BlockReason = ""
	return pick.Clone(), Result{NewEvents: ev, Floor: s.floor()}, true
}

// psBefore says whether to lies ahead of from on the way PENDING → READY → DISPATCHED → RUNNING.
func psBefore(from, to string) bool {
	order := map[string]int{StatusPending: 0, StatusReady: 1, StatusDispatched: 2, StatusRunning: 3}
	f, ok := order[from]
	return ok && order[to] > f
}

func psBackoffFor(retry int) int64 {
	if retry < 1 {
		return 0
	}
	if retry > len(psBackoff) {
		retry = len(psBackoff)
	}
	return psBackoff[retry-1]
}

func (s *MemStore) autoCountLocked(productID, except string, now int64) int {
	n := 0
	for i := range s.tasks {
		o := &s.tasks[i]
		if o.DeskID == productID && o.ID != except && o.AutoDispatch && o.AutoAt != 0 && o.AutoAt/86400 == now/86400 {
			n++
		}
	}
	return n
}

// PolicySyncNote records one step of a run (which repository is done) and renews the lease. It is a
// TaskMoved whose destination is the status the card already has: the timeline shows it, the status
// does not change.
func (s *MemStore) PolicySyncNote(ctx context.Context, taskID, text string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.taskByIDLocked(taskID)
	if t == nil || t.Status != StatusRunning {
		return Result{}, ErrNotFound
	}
	t.LeaseUntil = autoFixNow() + psLease
	ev := s.stepEventLocked(t, text)
	return Result{NewEvents: []Event{ev}, Floor: s.floor()}, nil
}

// stepEventLocked is the TaskMoved step note; its text is one of the closed phrases the timeline reads
// (policy_timeline.go) or a plain progress line. Caller holds s.mu.
func (s *MemStore) stepEventLocked(t *TaskRecord, text string) Event {
	return s.emit(TaskMoved, t.DeskID, t.ID+": "+text, KindInfo,
		EventPayload{Task: t.ID, Rule: rulePolicySync + ":step", Reason: text, To: t.Status})
}

// PolicySyncFinish ends a run: done (RUNNING → REVIEW → DONE), retry (RUNNING → READY with a backoff,
// until the budget is spent) or failed (RUNNING → FAILED with a closed code).
func (s *MemStore) PolicySyncFinish(ctx context.Context, taskID string, out psOutcome) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.taskByIDLocked(taskID)
	if t == nil || t.Status != StatusRunning {
		return Result{}, ErrNotFound
	}
	if out.Kind == "retry" && t.Retry >= psMaxRetries {
		out = psOutcome{Kind: "failed", Code: psBlockRetries, Text: out.Text}
	}
	now := autoFixNow()
	var ev []Event
	step := func(to, rule string) bool {
		mv, ok := s.moveTaskLocked(taskID, to, rule)
		if ok {
			ev = append(ev, mv)
		}
		return ok
	}
	note := func(kind string) {
		ev = append(ev, s.emit(TaskMoved, t.DeskID, taskID+": "+out.Text, kind,
			EventPayload{Task: taskID, Rule: rulePolicySync + ":result", Reason: out.Text, To: t.Status}))
	}
	switch out.Kind {
	case "done":
		if !step(StatusReview, rulePolicySync+":review") || !step(StatusDone, rulePolicySync+":done") {
			return Result{}, reject("the card cannot be closed from " + t.Status)
		}
		t.LeaseUntil, t.Retry, t.BlockReason = 0, 0, ""
		note(KindInfo)
		ev = append(ev, s.stepEventLocked(t, "selesai"))
	case "retry":
		if !step(StatusReady, rulePolicySync+":retry") {
			return Result{}, reject("the card cannot be requeued from " + t.Status)
		}
		t.Retry++
		t.LeaseUntil, t.LastBeatAt = 0, now
		note(KindWarn)
	default:
		if !step(StatusFailed, rulePolicySync+":failed") {
			return Result{}, reject("the card cannot fail from " + t.Status)
		}
		t.LeaseUntil, t.Retry, t.BlockReason = 0, 0, out.Code // a fresh budget for an operator's retry
		note(KindFail)
		ev = append(ev, s.stepEventLocked(t, "gagal ("+out.Code+")"))
	}
	return Result{NewEvents: ev, Floor: s.floor()}, nil
}

// ---------------------------------------------------------------- the worker

var reNonBranch = regexp.MustCompile(`[^a-z0-9]+`)

// psBranchName is gaos/policy-sync-<go-id>-r<rev>, lowercase, for the revision after the colon.
func psBranchName(d psDelta) string {
	rev := strings.TrimPrefix(d.ExternalID, d.PolicyID+":")
	rev = strings.Trim(reNonBranch.ReplaceAllString(strings.ToLower(rev), "-"), "-")
	if rev == "" {
		rev = "0"
	}
	return "gaos/policy-sync-" + strings.ToLower(d.PolicyID) + "-r" + rev
}

// psRepoResult is what one repository ended with.
type psRepoResult struct {
	Label string
	State string // "merged" or "already-applied"
	PR    psPR
}

func (r psRepoResult) String() string {
	if r.State == "merged" {
		return fmt.Sprintf("%s PR #%d merged", r.Label, r.PR.Number)
	}
	return r.Label + " already applied"
}

// psSyncRepo brings one repository to the delta: nothing to do when its files already say it,
// otherwise a branch, one commit per file, a verified read-back, a pull request, the merge and the
// deletion of the branch. Every step first looks at what an earlier attempt left.
func psSyncRepo(ctx context.Context, repo psRepo, base string, d psDelta,
	plan func(read func(string) (string, bool, error)) (psPlan, error), note func(string)) (psRepoResult, error) {
	res := psRepoResult{Label: repo.Label()}
	branch := psBranchName(d)
	p, err := plan(func(path string) (string, bool, error) { return repo.ReadFile(ctx, base, path) })
	if err != nil {
		var pe *psError
		if errors.As(err, &pe) {
			return res, err
		}
		return res, &psPermanent{code: psBlockParity, msg: repo.Label() + ": " + err.Error()}
	}
	exists, err := repo.BranchExists(ctx, branch)
	if err != nil {
		return res, err
	}
	pr, hasPR, err := repo.OpenPR(ctx, branch)
	if err != nil {
		return res, err
	}
	if len(p.Changes) == 0 { // already applied: tidy what an earlier attempt left and stop
		if hasPR {
			if err := repo.ClosePR(ctx, pr.Number); err != nil {
				return res, err
			}
		}
		if exists {
			if err := repo.DeleteBranch(ctx, branch); err != nil {
				return res, err
			}
		}
		res.State = "already-applied"
		return res, nil
	}
	// A branch from an earlier attempt is adopted only when every file on it is exactly what the plan
	// writes now; anything else is closed and rebuilt, so no half-state is ever merged.
	if exists {
		same, err := psBranchMatches(ctx, repo, branch, p)
		if err != nil {
			return res, err
		}
		if !same {
			if hasPR {
				if err := repo.ClosePR(ctx, pr.Number); err != nil {
					return res, err
				}
				hasPR = false
			}
			if err := repo.DeleteBranch(ctx, branch); err != nil {
				return res, err
			}
			exists = false
		}
	}
	if !exists {
		head, err := repo.BranchHead(ctx, base)
		if err != nil {
			return res, err
		}
		if err := repo.CreateBranch(ctx, branch, base, head); err != nil {
			return res, err
		}
		msg := "chore(policy): sync " + d.PolicyID + " governance (GAOS)"
		for _, c := range p.Changes {
			if err := repo.WriteFile(ctx, branch, c.Path, c.New, msg); err != nil {
				return res, err
			}
		}
		same, err := psBranchMatches(ctx, repo, branch, p)
		if err != nil {
			return res, err
		}
		if !same {
			return res, &psPermanent{code: psBlockParity, msg: repo.Label() + ": the branch does not read back as the plan wrote it"}
		}
		hasPR = false
	}
	if !hasPR {
		pr, err = repo.CreatePR(ctx, "Sinkronisasi tata kelola "+d.PolicyID+" (otomatis GAOS)", psPRBody(d, p), branch, base)
		if err != nil {
			return res, err
		}
		note(fmt.Sprintf("PR %s #%d dibuka", res.Label, pr.Number))
	}
	if err := repo.MergePR(ctx, pr.Number, "chore(policy): sync "+d.PolicyID+" governance (GAOS)"); err != nil {
		return res, err
	}
	res.State, res.PR = "merged", pr
	note(fmt.Sprintf("PR %s #%d ter-merge", res.Label, pr.Number))
	if err := repo.DeleteBranch(ctx, branch); err != nil {
		// The merge happened; a branch left behind is tidied by the next run's already-applied path.
		log.Printf("policy-sync: %s: the merged branch could not be deleted", repo.Label())
	}
	return res, nil
}

func psBranchMatches(ctx context.Context, repo psRepo, branch string, p psPlan) (bool, error) {
	for _, c := range p.Changes {
		got, ok, err := repo.ReadFile(ctx, branch, c.Path)
		if err != nil {
			return false, err
		}
		if !ok || got != c.New {
			return false, nil
		}
	}
	return true, nil
}

func psPRBody(d psDelta, p psPlan) string {
	var b strings.Builder
	b.WriteString("Perubahan otomatis dari GAOS (policy-sync) untuk menyelaraskan tata kelola kebijakan.\n\n")
	b.WriteString("- Kebijakan: " + d.PolicyID + " (revisi " + strings.TrimPrefix(d.ExternalID, d.PolicyID+":") + ")\n")
	b.WriteString("- Violation severity: " + d.Severity + "\n")
	b.WriteString("- Verifikator: " + fmtVerifiersMD(d.Verifiers) + "\n\n")
	b.WriteString("Berkas yang diubah:\n")
	for _, c := range p.Changes {
		b.WriteString("- " + c.Path + "\n")
	}
	b.WriteString("\nGerbang paritas lolos: hanya baris kebijakan ini yang berubah dan severity di katalog, Markdown, serta HTML sama. PR ini digabung otomatis.\n")
	return b.String()
}

// psRun does one claimed card's work and says how it ended.
func psRun(ctx context.Context, cfg psConfig, t TaskRecord, note func(string)) psOutcome {
	d, err := parsePSDelta(t.PolicyDelta)
	if err != nil {
		return psOutcome{Kind: "failed", Code: psBlockDelta, Text: "policy-sync: " + err.Error()}
	}
	gh, gitea, err := psOpenRepos(cfg)
	if err != nil {
		return psFail(err, nil)
	}
	var done []string
	note("diklaim worker")
	r1, err := psSyncRepo(ctx, gh, cfg.Branch, d, func(read func(string) (string, bool, error)) (psPlan, error) { return planPolicyRepo(read, d) }, note)
	if err != nil {
		return psFail(err, done)
	}
	done = append(done, r1.String())
	note(r1.String())
	r2, err := psSyncRepo(ctx, gitea, cfg.Branch, d, func(read func(string) (string, bool, error)) (psPlan, error) { return planDocsRepo(read, d) }, note)
	if err != nil {
		return psFail(err, done)
	}
	done = append(done, r2.String())
	note(r2.String())
	if cfg.DeployURL != "" {
		sha, err := psDeploy(ctx, cfg, note)
		if err != nil {
			return psFail(err, done)
		}
		if sha != "" {
			note("deploy selesai (" + sha + ")")
			done = append(done, "docs app deployed ("+sha+")")
		} else {
			note("deploy selesai")
			done = append(done, "docs app deployed")
		}
	}
	return psOutcome{Kind: "done", Text: "policy-sync done: " + strings.Join(done, "; ")}
}

func psFail(err error, done []string) psOutcome {
	prefix := "policy-sync stopped"
	if len(done) > 0 {
		prefix += " (done: " + strings.Join(done, "; ") + ")"
	}
	text := prefix + ": " + capRunes(err.Error(), 200)
	var pp *psPermanent
	if errors.As(err, &pp) {
		return psOutcome{Kind: "failed", Code: pp.code, Text: text}
	}
	if psIsTransient(err) {
		return psOutcome{Kind: "retry", Text: text}
	}
	return psOutcome{Kind: "failed", Code: psBlockForge, Text: text}
}

// policySyncPass claims and runs at most one card. It answers whether it ran one.
func policySyncPass(ctx context.Context, st Store) bool {
	cfg, ok := psConfigFromEnv()
	if !ok {
		return false
	}
	t, _, ok, err := st.PolicySyncClaim(ctx)
	if err != nil {
		log.Printf("policy-sync: a claim failed: %v", err)
		return false
	}
	if !ok {
		return false
	}
	limit := psPassLimit
	if cfg.DeployURL != "" {
		limit += psDeployMax
	}
	rctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out := psRun(rctx, cfg, t, func(text string) {
		if _, err := st.PolicySyncNote(ctx, t.ID, text); err != nil {
			log.Printf("policy-sync: a step note failed: %v", err)
		}
	})
	if _, err := st.PolicySyncFinish(ctx, t.ID, out); err != nil {
		log.Printf("policy-sync: a card could not be closed: %v", err)
	}
	return true
}

// policySyncLoop runs the worker on its own ticker, so a slow forge never delays the auto-fix pass.
func policySyncLoop(ctx context.Context, st Store) {
	tk := time.NewTicker(psTick)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			policySyncPass(ctx, st)
		}
	}
}

// PolicySyncClaim is the Store method over policySyncClaim.
func (s *MemStore) PolicySyncClaim(ctx context.Context) (TaskRecord, Result, bool, error) {
	t, r, ok := s.policySyncClaim()
	return t, r, ok, nil
}
