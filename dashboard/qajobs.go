package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// The QA-tool job runner (D-088, docs/designs/gaos-pr-agent-flows.md §8.1).
//
// The e2e:automation and e2e:run cards are not given to an agent. The QA tool's
// own machine already does generate -> write -> run -> repair -> approve ->
// push -> PR in the automation repository, so a model turn here would repeat
// work it already did. GAOS asks for a job and polls it:
//
//	POST /api/v1/gaos/automation   {product, caseCode, mode: "create"|"run"} -> 202 {job_id}
//	GET  /api/v1/gaos/jobs/{id}                                              -> {status, phase, job_type, error?}
//
// The scheduler never dispatches these cards (labelsAllowDispatch), so this
// runner is their only driver. A QA result never moves a task (BR-54); the
// job's own status is what closes the card.

// qaJob is the job's answer. It is decoded leniently on purpose: the QA tool
// owns the shape, and GAOS reads only the four fields it needs.
type qaJob struct {
	Status  string `json:"status"`
	Phase   string `json:"phase"`
	JobType string `json:"job_type"`
	Error   string `json:"error"`
	// PRURL and JobURL are optional (QA tool 2026-11-26): the pull request the job opened and
	// the job's page. The Pull requests page lists the first; the second is a link only on the
	// host GAOS_QA_ORIGIN names (qaLinkOK).
	PRURL  string `json:"pr_url"`
	JobURL string `json:"job_url"`
	// PushedSHA and AutoMerge (D-103 §4.1): the commit the QA tool pushed after
	// the approval, and whether it enabled GitHub auto-merge on the spec.
	PushedSHA string `json:"pushed_sha"`
	AutoMerge string `json:"auto_merge"`
}

// autoMergeOutcome maps the job's auto_merge to the words of a Done reason:
// "enabled", "refused:<token>" or "off"/absent. Anything else is "off".
func autoMergeOutcome(v string) string {
	switch {
	case v == "enabled":
		return "it merges when its required check passes"
	case strings.HasPrefix(v, "refused:"):
		why := capRunes(stripBR53(strings.TrimPrefix(v, "refused:")), 80)
		if why == "" || screenBody(why) {
			return "a person merges it (auto-merge refused)"
		}
		return "a person merges it (auto-merge refused: " + why + ")"
	}
	return "a person merges it"
}

// waiting reports whether the job waits for a person: the QA tool holds an open
// approval of the spec it wrote. That is a human wait, not work in progress.
func (j qaJob) waiting() bool { return strings.ToLower(j.Status) == "awaiting_approval" }

// final reports whether a status ends the job, and how.
func (j qaJob) final() (done, ok bool) {
	switch strings.ToLower(j.Status) {
	case "succeeded", "success", "completed", "done":
		return true, true
	case "failed", "error", "canceled", "cancelled":
		return true, false
	}
	return false, false
}

// qaRepositoryMismatch ends a card whose spec went, or would go, to another repository than the
// product's automation repository (D-170).
const qaRepositoryMismatch = "qa-repository-mismatch"

var errQARepository = errors.New("the QA tool writes to another repository")

// qaErrorCode is the code of a QA tool's JSON error, or "".
func qaErrorCode(body []byte) string {
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(body, &e)
	return e.Code
}

type qaStartAnswer struct {
	JobID string `json:"job_id"`
}

// qaStartIn is one automation request (D-103 §2.3). Kind and AutoMerge are
// sent only to a QA tool that lists the capability: omitted, the body is the
// one a tool without them has always received.
type qaStartIn struct {
	Product   string `json:"product"`
	CaseCode  string `json:"caseCode"`
	Mode      string `json:"mode"`
	Kind      string `json:"kind,omitempty"`
	AutoMerge *bool  `json:"auto_merge,omitempty"`
	// Repository is where the spec must be written (D-170): sent to a QA tool with the capability
	// "repository", which answers 409 when its own automation repository is another one.
	Repository string `json:"repository,omitempty"`
	// Note is an update's change note (D-111 §7.5): the automation planner's, stripped and capped.
	Note string `json:"note,omitempty"`
}

// startAutomation asks the QA tool for a job.
func (o *qaOutbound) startAutomation(ctx context.Context, in qaStartIn) (string, int, error) {
	code, body, err := o.do(ctx, "POST", "/api/v1/gaos/automation", nil, in)
	if err != nil {
		return "", 0, err
	}
	if code == 409 && qaErrorCode(body) == "repository-mismatch" {
		return "", code, errQARepository
	}
	if code != 202 && code != 200 {
		return "", code, fmt.Errorf("the QA tools answered HTTP %d", code)
	}
	var a qaStartAnswer
	if err := json.Unmarshal(body, &a); err != nil || a.JobID == "" || !validCursor(a.JobID) {
		return "", code, fmt.Errorf("the QA tools' job id is not short printable text")
	}
	return a.JobID, code, nil
}

// jobStatus reads a job.
func (o *qaOutbound) jobStatus(ctx context.Context, id string) (qaJob, int, error) {
	code, body, err := o.do(ctx, "GET", "/api/v1/gaos/jobs/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return qaJob{}, 0, err
	}
	if code < 200 || code > 299 {
		return qaJob{}, code, fmt.Errorf("the QA tools answered HTTP %d", code)
	}
	var j qaJob
	if err := json.Unmarshal(body, &j); err != nil {
		return qaJob{}, code, fmt.Errorf("the QA tools' job is not JSON")
	}
	return j, code, nil
}

// cancelJob asks the QA tool to stop a job and reject its open approval, so a
// spec approved late cannot open a pull request against a card GAOS has ended.
func (o *qaOutbound) cancelJob(ctx context.Context, id string) error {
	code, _, err := o.do(ctx, "POST", "/api/v1/gaos/jobs/"+url.PathEscape(id)+"/cancel", nil, nil)
	switch {
	case err != nil:
		return err
	case code == 404:
		return nil // the QA tool no longer knows the job: nothing to stop
	case code < 200 || code > 299:
		return fmt.Errorf("the QA tools answered HTTP %d", code)
	}
	return nil
}

// qaJobClient is the part of the outbound client the runner needs.
type qaJobClient interface {
	cancelJob(ctx context.Context, id string) error
	startAutomation(ctx context.Context, in qaStartIn) (string, int, error)
	jobStatus(ctx context.Context, id string) (qaJob, int, error)
	capabilities(ctx context.Context) map[string]bool
}

type qaTracked struct {
	jobID string
	card  TaskRecord
	// active is the time the job spent working; the timeout counts this, not the
	// time a person took to approve. waited is the time it spent waiting, summed
	// over every wait of the job, and is never reset: one budget per job.
	active   time.Duration
	waited   time.Duration
	lastPoll time.Time
	waiting  bool
	noticed  bool // the approval notice goes out once per job, not once per wait
	waits    int  // how many times the job entered the wait
	// caseCode is the case the job was started for ("" when the runner adopted the job after a
	// restart); recorded is set once the job's pull-request row was written (design §4.4).
	caseCode string
	recorded bool
	// kindNotSent: the card has a repository kind the QA tool could not be told
	// (D-103 §2.3); the final reason says so.
	kindNotSent bool
}

type qaJobRunner struct {
	st       Store
	qa       qaJobClient
	src      prSource // finds the pull request's body when the cache lost it; may be nil
	cache    *prContextCache
	nt       *notifier
	logf     func(string, ...any)
	interval time.Duration
	timeout  time.Duration // active (non-waiting) time
	// approvalWait is how long, in total, a job may wait for a person to approve
	// a spec before the card fails (GAOS_QA_APPROVAL_WAIT_HOURS, default 24).
	approvalWait time.Duration
	now          func() time.Time
	jobs         map[string]*qaTracked
	// autoMerge answers whether a product's spec may auto-merge (D-103 §4.1:
	// its switch and its band); nil = never.
	autoMerge func(ctx context.Context, productID string) bool
	// linkOrigin is GAOS_QA_ORIGIN as set explicitly ("" when unset or not a host name): the one
	// host a job's page may be linked on (qaLinkOK).
	linkOrigin string
}

const (
	qaJobInterval = 15 * time.Second
	qaJobTimeout  = 40 * time.Minute
)

// qaApprovalWaitFromEnv is how long a spec may wait for its approval.
func qaApprovalWaitFromEnv() time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GAOS_QA_APPROVAL_WAIT_HOURS")))
	switch {
	case err != nil || n <= 0:
		return 24 * time.Hour
	case n > 720: // thirty days; a larger value would also overflow a Duration
		log.Printf("qajobs: GAOS_QA_APPROVAL_WAIT_HOURS=%d is over 720; using 720", n)
		return 720 * time.Hour
	}
	return time.Duration(n) * time.Hour
}

func newQAJobRunner(st Store, qa qaJobClient, cache *prContextCache, nt *notifier, src prSource) *qaJobRunner {
	return &qaJobRunner{st: st, qa: qa, cache: cache, nt: nt, src: src, logf: func(string, ...any) {},
		interval: qaJobInterval, timeout: qaJobTimeout, approvalWait: qaApprovalWaitFromEnv(),
		now: time.Now, jobs: map[string]*qaTracked{}, linkOrigin: explicitQAOrigin()}
}

// Run drives the cards until the context ends.
func (r *qaJobRunner) Run(ctx context.Context) {
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Tick(ctx)
		}
	}
}

func isE2ECard(labels []string) (mode string, ok bool) {
	switch {
	case hasLabel(labels, LabelE2EAutomation):
		return "create", true
	case hasLabel(labels, LabelE2ERun):
		return "run", true
	}
	return "", false
}

// Tick polls the running jobs and starts the waiting ones.
func (r *qaJobRunner) Tick(ctx context.Context) {
	r.poll(ctx)
	masters, err := r.st.Masters(ctx)
	if err != nil {
		return
	}
	for _, m := range masters {
		cards, err := r.st.PRCards(ctx, m.ID)
		if err != nil {
			continue
		}
		for _, c := range cards {
			mode, ok := isE2ECard(c.Labels)
			if !ok || r.jobs[c.ID] != nil {
				continue
			}
			switch c.Status {
			case StatusPending, StatusReady, StatusRunning, StatusAwaitingInput:
				// RUNNING and AWAITING_INPUT with no tracked job are cards the
				// process lost on a restart: the job id is on the card.
				r.start(ctx, m.ID, c, mode)
			}
		}
	}
}

// caseCodeFor is the QA case a card is for: every automated case for a run,
// and the pull request's `QA-case: <code>` line for a new automation.
func (r *qaJobRunner) caseCodeFor(ctx context.Context, c TaskRecord, mode string) string {
	// An API automation run names its code in its key (D-099): read it before the
	// staging shortcut, which runs every case.
	if strings.HasPrefix(c.DedupKey, qaRunPrefix) {
		return qaRunCode(c.DedupKey)
	}
	// A staging create and a merged spec's run name their case in their key (D-103).
	if code := r.keyedCase(c); code != "" {
		return code
	}
	if mode == "run" {
		return "*"
	}
	body := ""
	revKey := strings.TrimSuffix(c.DedupKey, prJobE2EBuild) + prJobReviewer
	if v, ok := r.cache.get(revKey); ok {
		body = v.Body
	} else if owner, repo, n, ok := prKeyParts(c.DedupKey); ok && forgeHas(r.src, owner+"/"+repo) {
		if pr, err := r.src.pullRequest(ctx, owner, repo, n); err == nil {
			body = pr.Body
		}
	}
	// One parser of a pull request's body (prtemplate.go, D-100).
	if code := parsePRTemplate(body).QACase; validCursor(code) {
		return code
	}
	return ""
}

// The card keeps its job id in its reason, as "qa-job:<id> <text>".
const qaJobPrefix = "qa-job:"

// qaJobReason writes "qa-job:<id> case:<code> <text>" (D-103 §3.2): every reason
// carries the case, so a job adopted after a restart keeps it.
func qaJobReason(id, caseCode, text string) string {
	if caseCode != "" {
		return qaJobPrefix + id + " " + qaCasePrefix + caseCode + " " + text
	}
	return qaJobPrefix + id + " " + text
}

const qaCasePrefix = "case:"

// caseFromReason reads the case a card's reason carries, or "".
func caseFromReason(reason string) string {
	if !strings.HasPrefix(reason, qaJobPrefix) {
		return ""
	}
	f := strings.Fields(strings.TrimPrefix(reason, qaJobPrefix))
	if len(f) < 2 || !strings.HasPrefix(f[1], qaCasePrefix) {
		return ""
	}
	code := strings.TrimPrefix(f[1], qaCasePrefix)
	if !validCursor(code) {
		return ""
	}
	return code
}

// repoKindOf is the card's e2e-kind label value, or "".
func repoKindOf(labels []string) string {
	for _, l := range labels {
		if strings.HasPrefix(l, labelFamilyE2EKind+":") {
			return strings.TrimPrefix(l, labelFamilyE2EKind+":")
		}
	}
	return ""
}

// jobIDFromReason reads the job id a card's reason carries, or "".
func jobIDFromReason(reason string) string {
	if !strings.HasPrefix(reason, qaJobPrefix) {
		return ""
	}
	id := strings.Fields(strings.TrimPrefix(reason, qaJobPrefix))
	if len(id) == 0 || !validCursor(id[0]) {
		return ""
	}
	return id[0]
}

func (r *qaJobRunner) start(ctx context.Context, product string, c TaskRecord, mode string) {
	card := TaskRecord{ID: c.ID, DeskID: product, DedupKey: c.DedupKey, Labels: c.Labels}
	// A card that already names its job (a restart lost the runner's memory, or
	// an operator released a requeued card) is picked up, never started again:
	// a second `create` job could open a second pull request.
	if id := jobIDFromReason(c.BlockReason); id != "" {
		code := caseFromReason(c.BlockReason)
		if code == "" {
			code = r.keyedCase(c) // a staging create's key names its case (D-103 §3.2)
		}
		r.jobs[c.ID] = &qaTracked{jobID: id, card: card, lastPoll: r.now(), waiting: c.Status == StatusAwaitingInput, caseCode: code}
		return
	}
	// D-170: a spec is written only in the product's "Automation only" repository. A run writes nothing.
	target := ""
	if mode != "run" {
		m, err := r.st.Master(ctx, product)
		if err != nil {
			return
		}
		why := ""
		if target, why = automationTarget(m); target == "" {
			_, _ = r.st.ResolvePRCard(ctx, product, c.ID, StatusBlocked, "the automation script builder is not started: "+why)
			return
		}
	}
	// D-111: a case the automation planner named, which a person released, comes first.
	code, note := "", ""
	if pc, pm, pn := plannedCaseFromReason(c.BlockReason); pc != "" && mode == "create" && r.caseKnown(ctx, product, pc) {
		code, mode, note = pc, pm, pn
	} else {
		code = r.caseCodeFor(ctx, c, mode)
	}
	if code == "" {
		// Nothing is guessed: the automation planner decides (D-111), else a person names the case.
		reason := "no QA-case line in the pull request description; add `QA-case: <code>` there and move the card to Ready"
		if mode == "create" {
			if r2, handed := r.handToPlanner(ctx, product, c); handed {
				reason = r2
			} else if r2 != "" {
				reason += " (the automation planner was not started: " + r2 + ")"
			}
		}
		_, _ = r.st.ResolvePRCard(ctx, product, c.ID, StatusBlocked, reason)
		return
	}
	in := qaStartIn{Product: product, CaseCode: code, Mode: mode, Note: note}
	caps := r.qa.capabilities(ctx)
	if mode == "update" && !caps["update"] {
		_, _ = r.st.ResolvePRCard(ctx, product, c.ID, StatusBlocked, "the QA tool cannot update a spec yet; update it by hand")
		return
	}
	kindNotSent := false
	if k := repoKindOf(c.Labels); k != "" {
		if caps["kind"] {
			in.Kind = k
		} else {
			kindNotSent = true
		}
	}
	if caps["auto-merge"] && mode == "create" && r.autoMerge != nil {
		v := r.autoMerge(ctx, product)
		in.AutoMerge = &v
	}
	if target != "" && caps["repository"] {
		in.Repository = target
	}
	id, status, err := r.qa.startAutomation(ctx, in)
	switch {
	case errors.Is(err, errQARepository):
		r.fail(ctx, card, qaRepositoryMismatch)
		return
	case status == 404:
		r.fail(ctx, card, "qa-routes-missing")
		return
	case err != nil:
		r.fail(ctx, card, "qa-start-failed")
		return
	}
	if _, err := r.st.ResolvePRCard(ctx, product, c.ID, StatusRunning, qaJobReason(id, code, "started")); err != nil {
		r.logf("qajobs: the card could not be marked running")
	}
	r.jobs[c.ID] = &qaTracked{jobID: id, card: card, lastPoll: r.now(), caseCode: code, kindNotSent: kindNotSent}
}

// qaMaxWaits bounds how many times one job may enter the approval wait: a QA
// tool that flaps between waiting and running must not hold a card, or the
// notifier, for ever.
const qaMaxWaits = 5

func (r *qaJobRunner) poll(ctx context.Context) {
	for id, t := range r.jobs {
		now := r.now()
		// Time is charged to the state the job was in since the last look.
		if t.waiting {
			t.waited += now.Sub(t.lastPoll)
		} else {
			t.active += now.Sub(t.lastPoll)
		}
		t.lastPoll = now
		// A card an operator canceled ends the job too: the QA tool stops it and
		// rejects its approval, so nothing opens a pull request for a dead card.
		if r.cardCanceled(ctx, t.card) {
			delete(r.jobs, id)
			r.cancel(ctx, t.jobID)
			continue
		}
		// Ask first, then apply the limits, so an approval given in the last
		// interval before a cap is seen.
		j, _, err := r.qa.jobStatus(ctx, t.jobID)
		if err == nil {
			r.recordQARow(ctx, t, j) // on every poll, the final one included, before the job is dropped
			if done, ok := j.final(); done {
				delete(r.jobs, id)
				if ok && r.wroteElsewhere(ctx, t, j) {
					r.fail(ctx, t.card, qaRepositoryMismatch)
				} else if ok {
					_, _ = r.st.ResolvePRCard(ctx, t.card.DeskID, t.card.ID, StatusRunning, qaJobReason(t.jobID, t.caseCode, "finished")) // a no-op unless it waited
					_, _ = r.st.ResolvePRCard(ctx, t.card.DeskID, t.card.ID, StatusDone, r.doneReason(t, j))
				} else {
					r.fail(ctx, t.card, "qa-job-failed")
				}
				continue
			}
			switch {
			case j.waiting() && !t.waiting:
				t.waits++
				if t.waits > qaMaxWaits {
					delete(r.jobs, id)
					r.cancel(ctx, t.jobID)
					r.fail(ctx, t.card, "qa-job-flapping")
					continue
				}
				// A person must approve the spec: Needs you, the clock stops.
				t.waiting = true
				_, _ = r.st.ResolvePRCard(ctx, t.card.DeskID, t.card.ID, StatusAwaitingInput,
					qaJobReason(t.jobID, t.caseCode, "the QA tool waits for you to approve the spec (open the QA Inbox)"))
				if !t.noticed && r.nt != nil {
					t.noticed = true
					r.nt.Notify(ctx, t.card, "e2e:approval", "e2e spec waits for approval")
				}
			case !j.waiting() && t.waiting:
				// Answered: the job works again, and so does the clock.
				t.waiting = false
				_, _ = r.st.ResolvePRCard(ctx, t.card.DeskID, t.card.ID, StatusRunning, qaJobReason(t.jobID, t.caseCode, "resumed after approval"))
			}
		}
		if t.waited > r.approvalWait {
			delete(r.jobs, id)
			r.cancel(ctx, t.jobID)
			r.fail(ctx, t.card, "qa-approval-timeout")
			continue
		}
		if t.active > r.timeout {
			delete(r.jobs, id)
			r.cancel(ctx, t.jobID)
			r.fail(ctx, t.card, "qa-job-timeout")
		}
	}
}

// cancel asks the QA tool to stop a job. Best effort: a failure is logged and
// never blocks the card from ending.
func (r *qaJobRunner) cancel(ctx context.Context, jobID string) {
	if err := r.qa.cancelJob(ctx, jobID); err != nil {
		r.logf("qajobs: the QA tool could not cancel a job: %v", err)
	}
}

// cardCanceled reports whether an operator canceled the card.
func (r *qaJobRunner) cardCanceled(ctx context.Context, card TaskRecord) bool {
	cards, err := r.st.PRCards(ctx, card.DeskID)
	if err != nil {
		return false
	}
	for _, c := range cards {
		if c.ID == card.ID {
			return c.Status == StatusCanceled
		}
	}
	return false
}

// fail ends the card FAILED with a class and tells the person who must act.
func (r *qaJobRunner) fail(ctx context.Context, card TaskRecord, reason string) {
	_, _ = r.st.ResolvePRCard(ctx, card.DeskID, card.ID, StatusFailed, reason)
	if r.nt != nil {
		r.nt.Notify(ctx, card, "e2e:failure", "e2e "+reason)
	}
}

// recordQARow writes the job's pull request as a Pull requests row, once per job (design §4.4).
// Only a pull request of an automation repository the product lists makes a row; anything else is
// ignored with no GitHub call. The job's page becomes a link only when it passes qaLinkOK.
func (r *qaJobRunner) recordQARow(ctx context.Context, t *qaTracked, j qaJob) {
	if t.recorded || j.PRURL == "" {
		return
	}
	// The approved commit is recorded with the row (D-103 §4.2): a tool that reports
	// auto-merge is waited for until it also reports pushed_sha, or the job ends.
	sha := ""
	if shaRe.MatchString(j.PushedSHA) {
		sha = strings.ToLower(j.PushedSHA)
	}
	done, _ := j.final()
	waitSHA := sha == "" && !done && r.qa.capabilities(ctx)["auto-merge"]
	owner, repo, n, ok := parseGitHubPRURL(j.PRURL)
	if !ok || t.caseCode == "*" {
		t.recorded = true
		return
	}
	row := PullRequest{ProductID: t.card.DeskID, Repo: owner + "/" + repo, Number: n, Kind: PRKindQA,
		State: PRStateOpen, TaskID: t.card.ID, QAJob: t.jobID, QACase: t.caseCode,
		QALink: qaLinkOK(r.linkOrigin, j.JobURL), QASha: sha}
	if _, err := r.st.UpsertPullRequest(ctx, row); err != nil && !errors.Is(err, ErrRejected) {
		r.logf("qajobs: the pull request of a job could not be recorded")
		return // a store failure is retried on the next poll
	}
	if !waitSHA {
		t.recorded = true // recorded, or refused for good (a repository the product does not list)
	}
}

// wroteElsewhere reports a create or update whose pull request is not in the product's automation
// repository (D-170): the check for a QA tool that cannot be told the repository.
func (r *qaJobRunner) wroteElsewhere(ctx context.Context, t *qaTracked, j qaJob) bool {
	if mode, _ := isE2ECard(t.card.Labels); mode != "create" || j.PRURL == "" {
		return false
	}
	owner, repo, _, ok := parseGitHubPRURL(j.PRURL)
	m, err := r.st.Master(ctx, t.card.DeskID)
	if !ok || err != nil {
		return false
	}
	return !containsFold(automationRepos(m), owner+"/"+repo)
}

// keyedCase is the case a card's key names: a staging create's or a merged
// spec's run (D-103 §3.2, §4.2); "" otherwise.
func (r *qaJobRunner) keyedCase(c TaskRecord) string {
	switch {
	case strings.HasPrefix(c.DedupKey, stagingCreatePrefix):
		return stagingCreateCase(c.DedupKey)
	case strings.HasPrefix(c.DedupKey, qaMergedPrefix):
		return qaMergedCase(c.DedupKey)
	}
	return ""
}

// doneReason is a succeeded job's final reason (D-103 §3.2): a create that
// opened its spec pull request says so, with a link GAOS rebuilt and how it
// merges; a kind the QA tool could not be told is said last.
func (r *qaJobRunner) doneReason(t *qaTracked, j qaJob) string {
	reason := "qa job succeeded"
	if mode, _ := isE2ECard(t.card.Labels); mode == "create" && j.PRURL != "" {
		if owner, repo, n, ok := parseGitHubPRURL(j.PRURL); ok {
			reason = fmt.Sprintf("spec PR open (%s); %s", prPageURL(owner+"/"+repo, n), autoMergeOutcome(j.AutoMerge))
		} else {
			reason = "spec PR open; " + autoMergeOutcome(j.AutoMerge)
		}
		if t.caseCode != "" {
			reason = qaCasePrefix + t.caseCode + " " + reason
		}
	}
	if t.kindNotSent {
		reason += " (kind not sent)"
	}
	return reason
}

// explicitQAOrigin is GAOS_QA_ORIGIN when it is set and a host name, else "". Unlike qaOrigin it
// never falls back to the host of GAOS_QA_URL: that is the API host, not the page's.
func explicitQAOrigin() string {
	v := strings.TrimSpace(os.Getenv("GAOS_QA_ORIGIN"))
	if originPattern.MatchString(v) {
		return v
	}
	return ""
}

// qaRunCode is the case code of a qa-run/<product>/<client>/<code|ALL>/<externalId>:e2e-run key.
func qaRunCode(key string) string {
	parts := strings.Split(strings.TrimPrefix(key, qaRunPrefix), "/")
	if len(parts) < 4 {
		return ""
	}
	if parts[2] == "ALL" {
		return "*"
	}
	return parts[2]
}

// proposeCases sends a bundle's test plan to the QA tool (D-100 §7.7).
func (o *qaOutbound) proposeCases(ctx context.Context, in caseProposalIn) (caseProposalOut, error) {
	code, body, err := o.doWithin(ctx, qaProposalCall, "POST", "/api/v1/gaos/case-proposals", nil, in)
	if err != nil {
		return caseProposalOut{}, err
	}
	if code != 200 {
		return caseProposalOut{}, qaRefusal(code, body)
	}
	var out caseProposalOut
	if err := json.Unmarshal(body, &out); err != nil {
		return caseProposalOut{}, fmt.Errorf("the QA tools' answer is not JSON")
	}
	return out, nil
}

// qaRefusal is a non-200 answer of the QA tool as an error that carries the tool's own reason: the
// "error" field of its JSON body, on one line, at most qaRefusalMax bytes. A body that is not that
// JSON, or a reason the egress detectors fire on, leaves only the status, so a refusal never
// repeats a secret.
func qaRefusal(code int, body []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil {
		if why := qaTrim(e.Error, qaRefusalMax); why != "" && !screenBody(why) {
			return fmt.Errorf("the QA tools answered HTTP %d: %s", code, why)
		}
	}
	return fmt.Errorf("the QA tools answered HTTP %d", code)
}

const qaRefusalMax = 160

// caseKnown reports a case the product's catalog holds (D-111: a planned case is checked again at
// release).
func (r *qaJobRunner) caseKnown(ctx context.Context, product, code string) bool {
	page, err := r.st.QaCases(ctx, product, QaQuery{Limit: 500, Epic: epicOfCase(code)})
	if err != nil {
		return false
	}
	for _, c := range page.Items {
		if c.CaseID == code {
			return true
		}
	}
	return false
}

// handToPlanner plans (or finds) the automation planner of an e2e card with no case (D-111 §7.2 (a)).
// handed reports the card now waits on a planner, with the reason to show; otherwise reason names
// why no planner was started ("" when the card is not a pull request's).
func (r *qaJobRunner) handToPlanner(ctx context.Context, product string, c TaskRecord) (reason string, handed bool) {
	owner, repo, n, ok := prKeyParts(c.DedupKey)
	if !ok || !strings.HasSuffix(c.DedupKey, ":"+prJobE2EBuild) {
		return "", false
	}
	base := "pr:" + owner + "/" + repo + "#" + itoa(n)
	cards, _ := r.st.PRCards(ctx, product)
	byKey := map[string]TaskRecord{}
	for _, x := range cards {
		byKey[x.DedupKey] = x
	}
	for gen := 1; gen <= plannerMaxGen; gen++ {
		src := base
		if gen > 1 {
			src = base + "~" + itoa(gen)
		}
		if x, ok := byKey[plannerKey(product, src)]; ok {
			if !finished(x.Status) {
				return "automation planner " + x.ID + " is deciding the case", true
			}
			continue // that generation ended without a case: try the next
		}
		t, _, res, err := r.st.PlanAutomationPlanner(ctx, product, src, "Automation plan for "+owner+"/"+repo+"#"+itoa(n), r.now().Unix())
		switch {
		case err != nil:
			return "error", false
		case t.ID == "":
			return res.Skipped, false
		}
		return "automation planner " + t.ID + " is deciding the case", true
	}
	return "planned " + itoa(plannerMaxGen) + " times already", false
}
