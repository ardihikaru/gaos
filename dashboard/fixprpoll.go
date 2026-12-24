package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// Following the pull request (D-091, design §9.1) and the excerpt retention
// (§5.1). One loop, one goroutine: every non-final FixPR with a number is read
// from GitHub with the READ token every 5 minutes for its first 7 days, then
// hourly, and no longer after 30 days. A change is one transaction: the record,
// FixPRStateChanged and the defect's move (§5.2). The loop keeps nothing a
// restart would lose: it recomputes from the stored records.

// The poll cadence.
const (
	fixPRPollTick     = 30 * time.Second
	fixPRPollFast     = 5 * time.Minute
	fixPRPollSlow     = time.Hour
	fixPRFastWindow   = 7 * 24 * time.Hour
	fixPRPollLifetime = 30 * 24 * time.Hour
	fixPRBackoffCap   = time.Hour
)

// BlockPRClosed is the reason of the card planned when a pull request closes
// unmerged.
const BlockPRClosed = "autofix-pr-closed"

// RuleFixPRPoll names the actor of a move the poller makes.
const RuleFixPRPoll = "autofix-pr-poll"

// ghPRState is what the poller reads of a pull request.
type ghPRState struct {
	Draft, Merged bool
	State         string
	Title, Author string
	Head, Base    string
	Body          string // the PR template (D-100); pullRequest already reads it
	HeadSHA       string // D-103 §4.2: a merged spec runs only at its approved commit
	// Labels are those of ailabels.go; LabelsRead is false on a forge without them (D-158).
	Labels     []string
	LabelsRead bool
	// The totals (D-168); GitLab names no lines.
	ChangedFiles, Additions, Deletions int
}

// pullState reads a pull request's draft flag, merged flag, state, title, author and branches.
func (c *ghClient) pullState(ctx context.Context, owner, repo string, n int) (ghPRState, error) {
	pr, err := c.pullRequest(ctx, owner, repo, n)
	if err != nil {
		return ghPRState{}, err
	}
	return ghPRState{Draft: pr.Draft, Merged: pr.Merged, State: pr.State, Title: pr.Title,
		Author: pr.User.Login, Head: pr.Head.Ref, Base: pr.Base.Ref, Body: pr.Body, HeadSHA: pr.Head.SHA,
		Labels: prAILabels(pr), LabelsRead: true,
		ChangedFiles: pr.ChangedFiles, Additions: pr.Additions, Deletions: pr.Deletions}, nil
}

// prRowStateOf maps what GitHub says to a PullRequest row's state.
func prRowStateOf(s ghPRState) string {
	switch {
	case s.Merged:
		return PRStateMerged
	case s.State == "closed":
		return PRStateClosed
	case s.Draft:
		return PRStateDraft
	}
	return PRStateOpen
}

// fixPRFinal reports whether a record's state is one that is never polled again.
func fixPRFinal(state string) bool { return state == FixPRMerged || state == FixPRClosed }

// fixPRStateOf maps what GitHub says to the record's state.
func fixPRStateOf(draft, merged bool, state string) string {
	switch {
	case merged:
		return FixPRMerged
	case state == "closed":
		return FixPRClosed
	case draft:
		return FixPRDraft
	}
	return FixPRReady
}

// fixPRInterval is how long to wait between two reads of a record of this age;
// stop is true once the record is past its 30 days.
func fixPRInterval(age time.Duration) (every time.Duration, stop bool) {
	switch {
	case age >= fixPRPollLifetime:
		return 0, true
	case age < fixPRFastWindow:
		return fixPRPollFast, false
	}
	return fixPRPollSlow, false
}

// FixPollStatus is what the Auto-fix view shows of the poller. LastError is a
// class (ghErrorClass), never a response body.
type FixPollStatus struct {
	LastPoll  time.Time
	LastError string
	Polled    int // reads in the last pass
}

// fixPRPoller is the loop's state.
type fixPRPoller struct {
	st Store
	// gh is the per-repo reader (D-113): pullState, the bundle pass and the unit
	// context; fg is the router behind it, for the unit checks' GitHub-only reads
	// (fg.github()). Both nil: only the retention runs.
	gh   forgeReader
	fg   *forges
	now  func() time.Time
	logf func(string, ...any)

	mu    sync.Mutex
	due   map[string]time.Time
	fails map[string]int
	// baseTried marks a fix record whose base was read once after its 30 days.
	baseTried map[string]bool
	lastDay   int64
	status    FixPollStatus
	haveDay   bool
	// alert posts the missing-code comment and line (D-100 §7.4); set in main.go.
	alert prAlerter
	// labels adds a label that a pull request should have (D-158). Nil: none.
	labels *aiLabeler
	// reReview plans the review a label asks for (D-158). Nil: none.
	reReview func(ctx context.Context, m Master, owner, repo string, n int, labels []string)
	// resize follows the size of an open pull request (D-168). Nil: none.
	resize func(ctx context.Context, m Master, row PullRequest, gs ghPRState)
	// ghSrc replaces gh for the bundle pass in tests.
	ghSrc bundleSource
	// tracker is the task-tracker link (D-104, D-118): it validates a row's task code. nil: no check.
	tracker *trackerLink
	// mergeMemo is the merge write-back's memory of each wait (D-132 §4.2): when to try again and
	// why it is still pending. Lost on restart.
	mergeMemo map[string]mergeWaitMem
	// The unit checks (D-105, unitpoll.go): the pass counter, the product the last unit
	// pass served, the context builds tried, and the group notice (nil: none is sent).
	unitN      int
	unitLast   string
	unitCtx    map[string]time.Time
	unitNotify func(ctx context.Context, productID string, pr int, text, cardID string)
	// D-124: the rows being read now (one reader per row: the poll or a re-sync), and the times
	// of the re-syncs of the last minute (at most resyncPerMinute).
	busy    map[string]bool
	resyncs []time.Time
	own     *repositoryPRs // D-156; nil when repository tasks are off
}

// bundleGH is the GitHub source of the bundle pass: nil when there is none.
func (p *fixPRPoller) bundleGH() bundleSource {
	if p.ghSrc != nil {
		return p.ghSrc
	}
	if p.gh != nil {
		return p.gh
	}
	return nil
}

// newFixPRPollerForges is newFixPRPoller with the whole router (D-114): the
// GitLab client reads the pull-request states of GitLab entries too.
func newFixPRPollerForges(st Store, fg *forges) *fixPRPoller {
	p := newFixPRPoller(st, nil)
	if fg != nil {
		p.fg = fg
		p.gh = fg
	}
	return p
}

func newFixPRPoller(st Store, gh *ghClient) *fixPRPoller {
	p := &fixPRPoller{st: st, now: time.Now, logf: log.Printf,
		due: map[string]time.Time{}, fails: map[string]int{}, baseTried: map[string]bool{}}
	if gh != nil { // never a typed nil in the interface
		p.fg = newForges(gh, nil)
		p.gh = p.fg
	}
	return p
}

// Status answers the poller's last poll and last error class.
func (p *fixPRPoller) Status() FixPollStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

// Run passes until ctx ends.
func (p *fixPRPoller) Run(ctx context.Context) {
	p.Pass(ctx)
	tk := time.NewTicker(fixPRPollTick)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			p.Pass(ctx)
		}
	}
}

// Pass is one pass: the retention once per UTC day, then every due record.
func (p *fixPRPoller) Pass(ctx context.Context) {
	f, err := p.st.Snapshot(ctx)
	if err != nil || f.Stats.Replay {
		return
	}
	now := p.now()
	p.retain(ctx, now)
	// A review that ends in REVIEW after its pull request merged has no poll left
	// to finish it; this sweep does, every tick (design §3.1).
	if _, err := p.st.FinishMergedReviews(ctx); err != nil {
		p.logf("pull requests: merged reviews could not be finished: %v", err)
	}
	// D-120: a merged pull request's blocked e2e card nobody waits on frees the card cap.
	if _, err := p.st.CancelMergedBlockedE2E(ctx); err != nil {
		p.logf("pull requests: merged e2e cards could not be canceled: %v", err)
	}
	if p.gh == nil {
		return
	}
	polled := 0
	for _, d := range f.Desks {
		m, err := p.st.Master(ctx, d.ID)
		if err != nil {
			continue
		}
		recs, err := p.st.FixPRs(ctx, d.ID)
		if err != nil {
			continue
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].ID < recs[j].ID })
		for _, r := range recs {
			if ctx.Err() != nil {
				return
			}
			if p.pollOne(ctx, r, m, now) {
				polled++
			}
		}
		rows, err := p.st.PullRequests(ctx, d.ID)
		if err != nil {
			continue
		}
		for _, row := range rows {
			if ctx.Err() != nil {
				return
			}
			if p.pollRow(ctx, row, m, now) {
				polled++
			}
		}
	}
	if polled > 0 {
		p.mu.Lock()
		p.status.LastPoll, p.status.Polled = now, polled
		p.mu.Unlock()
	}
	// D-132: the merge write-back, after the polls that mark merged rows.
	var products []string
	for _, d := range f.Desks {
		products = append(products, d.ID)
	}
	p.mergeSweep(ctx, products, now)
	p.own.watch(ctx, now) // D-156: the pull requests of repository cards
	p.bundlePass(ctx, now)
	p.plannerPass(ctx) // D-111 §7.3: the planners' contexts, after the bundles'
	// The unit checks (D-105 §5.1): every fourth pass, 2 minutes at the 30 s tick.
	p.mu.Lock()
	run := p.unitN%unitPassEvery == 0
	p.unitN++
	p.mu.Unlock()
	if run {
		p.unitPass(ctx, now)
	}
}

// retain empties the excerpts of records last seen 30 days ago, once per UTC day.
func (p *fixPRPoller) retain(ctx context.Context, now time.Time) {
	day := now.Unix() / 86400
	p.mu.Lock()
	if p.haveDay && p.lastDay == day {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	// The unit watches' retention (D-105 §4.2): its own branch, so a failed excerpt
	// retention never skips it.
	if _, err := p.st.PruneUnitWatches(ctx, now.Unix()-unitWatchKeepDays*86400); err != nil {
		p.logf("unit checks: pruning the watches failed: %v", err)
	}
	if _, err := p.st.ExpireExcerpts(ctx, now.Unix()); err != nil {
		p.logf("autofix: the excerpt retention failed: %v", err)
		return
	}
	if _, err := p.st.PrunePullRequests(ctx, now.Unix()-pullRequestPruneSeconds); err != nil {
		p.logf("pull requests: pruning failed: %v", err)
		return
	}
	p.mu.Lock()
	p.lastDay, p.haveDay = day, true
	p.mu.Unlock()
}

// pollOne reads one fix record if it is due, and asks for the review its labels ask for. It answers whether it
// read GitHub.
func (p *fixPRPoller) pollOne(ctx context.Context, r FixPR, m Master, now time.Time) bool {
	read, gs := p.readOne(ctx, r, m, now)
	if owner, repo, ok := ghOwnerRepo(r.Repo); ok && prRowStateOf(gs) == PRStateOpen {
		p.askReReview(ctx, m, owner, repo, r.Number, gs.Labels)
	}
	return read
}

func (p *fixPRPoller) askReReview(ctx context.Context, m Master, owner, repo string, n int, labels []string) {
	if p.reReview != nil && (containsFold(labels, LabelReReview1) || containsFold(labels, LabelReReview2)) {
		p.reReview(ctx, m, owner, repo, n, labels)
	}
}

// readOne is pollOne's read: whether it asked GitHub, and what GitHub said.
func (p *fixPRPoller) readOne(ctx context.Context, r FixPR, m Master, now time.Time) (read bool, gs ghPRState) {
	if fixPRFinal(r.State) || r.Number <= 0 || (r.State != FixPRDraft && r.State != FixPRReady) {
		return false, gs
	}
	owner, repo, ok := ghOwnerRepo(r.Repo)
	if !ok || !productOwns(defectOwnedRepos(m), owner, repo) {
		return false, gs // a repository the product no longer owns is not read (design §4.2)
	}
	every, stop := fixPRInterval(now.Sub(time.Unix(r.CreatedAt, 0)))
	if stop {
		// Past the 30 days a record with no base is read once more to learn it (design §4.2).
		p.mu.Lock()
		tried := p.baseTried[r.ID]
		p.mu.Unlock()
		if r.Base != "" || tried {
			return false, gs
		}
		every = fixPRPollSlow
	}
	p.mu.Lock()
	if t, ok := p.due[r.ID]; ok && now.Before(t) {
		p.mu.Unlock()
		return false, gs
	}
	p.mu.Unlock()
	gs, err := p.gh.pullState(ctx, owner, repo, r.Number)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		if ctx.Err() != nil {
			return true, gs
		}
		p.fails[r.ID]++
		wait := every
		for i := 0; i < p.fails[r.ID] && wait < fixPRBackoffCap; i++ {
			wait *= 2
		}
		wait = min(wait, fixPRBackoffCap)
		p.due[r.ID] = now.Add(wait)
		p.status.LastError = ghErrorClass(err)
		p.logf("autofix: reading %s#%d failed: %s", r.Repo, r.Number, p.status.LastError)
		return true, gs
	}
	delete(p.fails, r.ID)
	p.due[r.ID] = now.Add(every)
	p.status.LastError = ""
	p.baseTried[r.ID] = true
	to := fixPRStateOf(gs.Draft, gs.Merged, gs.State)
	base := ""
	if prRefOK(gs.Base) {
		base = gs.Base
	}
	// The poll writes when the state changed OR the base is empty and now known (the back-fill
	// for a record opened before the base was kept).
	if to == r.State && (r.Base != "" || base == "") {
		return true, gs
	}
	next := r
	next.State, next.UpdatedAt = to, now.Unix()
	if r.Base == "" {
		next.Base = base
	}
	p.mu.Unlock()
	_, err = p.st.AdvanceFixPR(ctx, r.ProductID, next)
	p.mu.Lock()
	if err != nil && !errors.Is(err, ErrNotFound) {
		p.logf("autofix: the state of %s#%d could not be recorded: %v", r.Repo, r.Number, err)
		delete(p.due, r.ID)
	}
	return true, gs
}

// pollRow reads one review or QA pull-request row if it is due: the same cadence as a fix record
// for 7 days, hourly after, and no longer after 90 days (design §4.2). The row's repository must
// still be one the product follows for its kind.
func (p *fixPRPoller) pollRow(ctx context.Context, r PullRequest, m Master, now time.Time) bool {
	if prFinal(r.State) {
		return false
	}
	owner, repo, ok := ghOwnerRepo(r.Repo)
	if !ok || !productOwns(prRepos(&m, r.Kind), owner, repo) {
		return false
	}
	age := now.Sub(time.Unix(r.OpenedAt, 0))
	if age >= time.Duration(pullRequestPollSeconds)*time.Second {
		return false
	}
	every := fixPRPollFast
	if age >= fixPRFastWindow {
		every = fixPRPollSlow
	}
	id := "row:" + r.Key
	p.mu.Lock()
	if t, ok := p.due[id]; ok && now.Before(t) {
		p.mu.Unlock()
		return false
	}
	// D-124: one reader per row. A re-sync holding the row makes this pass skip it.
	if !p.takeRowLocked(id) {
		p.mu.Unlock()
		return false
	}
	p.mu.Unlock()
	defer p.releaseRow(id)
	gs, err := p.gh.pullState(ctx, owner, repo, r.Number)
	p.mu.Lock()
	if err != nil {
		if ctx.Err() != nil {
			p.mu.Unlock()
			return true
		}
		p.fails[id]++
		wait := every
		for i := 0; i < p.fails[id] && wait < fixPRBackoffCap; i++ {
			wait *= 2
		}
		p.due[id] = now.Add(min(wait, fixPRBackoffCap))
		p.status.LastError = ghErrorClass(err)
		p.logf("pull requests: reading %s#%d failed: %s", r.Repo, r.Number, p.status.LastError)
		p.mu.Unlock()
		return true
	}
	delete(p.fails, id)
	p.due[id] = now.Add(every)
	p.status.LastError = ""
	p.mu.Unlock()
	row, err := p.recordRow(ctx, r, gs, now)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			p.mu.Lock()
			delete(p.due, id)
			p.mu.Unlock()
		}
		return true
	}
	p.labels.repair(ctx, row)
	if p.resize != nil {
		p.resize(ctx, m, row, gs)
	}
	if row.Kind == PRKindReview && row.State == PRStateOpen {
		p.askReReview(ctx, m, owner, repo, row.Number, row.Labels)
	}
	return true
}

// recordRow records one read of a review or QA row: its template (a template-listed product's
// review row), then its state, then the two template alerts. It holds no lock. It answers the row
// as it now stands (r when the store answered none) and the error of recording the state; the
// caller decides what a failure reschedules (pollRow) or answers (ResyncRow, D-124).
func (p *fixPRPoller) recordRow(ctx context.Context, r PullRequest, gs ghPRState, now time.Time) (PullRequest, error) {
	// D-100 (BR-64): a listed product's review row reads its template BEFORE the poll records
	// CheckedAt. ApplyBundleLinks marks a row never polled (CheckedAt == 0) as templateSeen, and
	// that first read is the only one that can: a row whose pr.opened planned no card (the
	// daily cap, a skip, a duplicate) reaches its template here for the first time. Recording
	// CheckedAt first silenced both template alerts for every such row (v0.66.3).
	var tmpl prTemplate
	templated := r.Kind == PRKindReview && templateProducts()[r.ProductID]
	if templated {
		tmpl = parsePRTemplate(gs.Body)
		if _, _, err := p.st.ApplyBundleLinks(ctx, r.ProductID, r.Key, tmpl, now.Unix()); err != nil && !errors.Is(err, ErrNotFound) {
			p.logf("pull requests: the template of %s#%d could not be recorded: %v", r.Repo, r.Number, err)
		}
	}
	f := PRFields{State: prRowStateOf(gs), Title: gs.Title, Author: gs.Author, HeadRef: gs.Head, BaseRef: gs.Base, CheckedAt: now.Unix(), HeadSHA: gs.HeadSHA,
		Labels: gs.Labels, LabelsRead: gs.LabelsRead,
		CodeBefore: r.TaskCode} // D-132 §4.1: the code as read before this poll's template read
	res, err := p.st.AdvancePullRequest(ctx, r.ProductID, r.Key, f)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			p.logf("pull requests: %s#%d could not be recorded: %v", r.Repo, r.Number, err)
		}
		return r, err
	}
	out := r
	// The alerts are weighed on the row as it now stands: its template read above and its state
	// just recorded.
	for _, row := range res.PullRequests {
		if row.Key == r.Key {
			out = row
			if templated {
				p.maybeAlert(ctx, row, tmpl, now)
				p.maybeAlertUnknown(ctx, row, now)
			}
		}
	}
	return out, nil
}

// takeRowLocked marks a row as being read (D-124: one reader per row, the poll or a re-sync);
// false when another reader holds it. The caller holds p.mu.
func (p *fixPRPoller) takeRowLocked(id string) bool {
	if p.busy == nil {
		p.busy = map[string]bool{}
	}
	if p.busy[id] {
		return false
	}
	p.busy[id] = true
	return true
}

// releaseRow ends a read takeRowLocked started.
func (p *fixPRPoller) releaseRow(id string) {
	p.mu.Lock()
	delete(p.busy, id)
	p.mu.Unlock()
}

// ---------------------------------------------------------------- the re-sync (D-124)

// resyncPerMinute bounds the re-syncs of one instance: forge reads on the shared read token that
// a person, not the schedule, asks for.
const resyncPerMinute = 10

var (
	errResyncNoForge     = errors.New("re-sync: no forge reader")
	errResyncNotFollowed = errors.New("re-sync: the product no longer follows this repository")
	errResyncBusy        = errors.New("re-sync: the row is being read")
	errResyncRate        = errors.New("re-sync: too many in the last minute")
	errResyncReplay      = errors.New("re-sync: the floor is in replay")
	errResyncStore       = errors.New("re-sync: the read could not be recorded")
)

// ResyncRow reads one review row from the forge now, on an auto-fix admin's request (D-124), and
// records it. A row the poller still reads is recorded exactly as a poll read (recordRow). A row it
// no longer reads -- merged, closed, or older than pullRequestPollSeconds -- records only the task
// code its body names: no state, no CheckedAt, no links, no alert. actor is a hashed handle of the
// account, for the log line. It never touches the poll's schedule or back-off.
func (p *fixPRPoller) ResyncRow(ctx context.Context, productID, key, actor string, now time.Time) (PullRequest, error) {
	if p.gh == nil {
		return PullRequest{}, errResyncNoForge
	}
	if p.replaying(ctx) {
		return PullRequest{}, errResyncReplay
	}
	rows, err := p.st.PullRequests(ctx, productID)
	if err != nil {
		return PullRequest{}, err
	}
	var row PullRequest
	found := false
	for _, r := range rows {
		if r.Key == key {
			row, found = r, true
		}
	}
	m, merr := p.st.Master(ctx, productID)
	if !found || merr != nil {
		return PullRequest{}, ErrNotFound
	}
	owner, repo, ok := ghOwnerRepo(row.Repo)
	if !ok || !productOwns(prRepos(&m, row.Kind), owner, repo) {
		return PullRequest{}, errResyncNotFollowed
	}
	id := "row:" + row.Key
	p.mu.Lock()
	if !p.takeRowLocked(id) {
		p.mu.Unlock()
		return PullRequest{}, errResyncBusy
	}
	// The rate counts reads, so it is weighed after the row is taken: a busy refusal spends nothing.
	keep := p.resyncs[:0]
	for _, t := range p.resyncs {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	p.resyncs = keep
	if len(p.resyncs) >= resyncPerMinute {
		delete(p.busy, id)
		p.mu.Unlock()
		return PullRequest{}, errResyncRate
	}
	p.resyncs = append(p.resyncs, now)
	p.mu.Unlock()
	defer p.releaseRow(id)

	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	gs, err := p.gh.pullState(rctx, owner, repo, row.Number)
	cancel()
	if err != nil {
		p.logf("pull requests: re-sync of %s#%d failed: %s", row.Repo, row.Number, ghErrorClass(err))
		return PullRequest{}, err
	}
	if p.replaying(ctx) { // replay entered during the read: nothing is written
		return PullRequest{}, errResyncReplay
	}
	var got PullRequest
	if prFinal(row.State) || now.Sub(time.Unix(row.OpenedAt, 0)) >= time.Duration(pullRequestPollSeconds)*time.Second {
		t := parsePRTemplate(gs.Body)
		t.Links = nil // only the code: a row nobody follows any more pulls in no other row
		got, _, err = p.st.ApplyBundleLinks(ctx, productID, row.Key, t, now.Unix())
	} else {
		got, err = p.recordRow(ctx, row, gs, now)
	}
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return PullRequest{}, ErrNotFound
		}
		p.logf("pull requests: re-sync of %s#%d could not be recorded: %v", row.Repo, row.Number, err)
		return PullRequest{}, fmt.Errorf("%w: %v", errResyncStore, err)
	}
	p.logf("pull requests: re-sync of %s#%d by %s: task code %q", row.Repo, row.Number, actor, got.TaskCode)
	return got, nil
}

// replaying reports whether the floor is parked in the past (as Pass checks, BR-20).
func (p *fixPRPoller) replaying(ctx context.Context) bool {
	f, err := p.st.Snapshot(ctx)
	return err == nil && f.Stats.Replay
}

// ---------------------------------------------------------------- the store half

// AdvanceFixPR records a state change of a pull request: the record, the
// FixPRStateChanged event and, from §5.2, the defect's move, in one
// transaction. A record already in that state, or already final, is left alone.
func (s *MemStore) AdvanceFixPR(ctx context.Context, productID string, f FixPR) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.fixPRs[f.ID]
	if !ok || cur.ProductID != productID || s.masterPtr(productID) == nil {
		return Result{}, ErrNotFound
	}
	// A review fix whose base changed under it (GitHub retargets a draft whose base
	// branch went away after a merge, D-102 §7): the change is recorded and the
	// defect closed; GAOS closes nothing on GitHub, a person decides.
	if d := s.defects[cur.DefectKey]; d != nil && d.Kind == DefectKindReview && cur.Base != "" && f.Base != "" &&
		prRefOK(f.Base) && !strings.EqualFold(cur.Base, f.Base) {
		cur.Base = f.Base
		s.fixPRs[cur.ID] = cur
		res := Result{FixPRs: []FixPR{cur}}
		if !defectFinal(d.State) {
			res.NewEvents = []Event{s.setDefectStateLocked(d, DefectStateClosed, ReviewBaseChanged, "")}
			res.Defects = []Defect{d.Clone()}
		}
		return res, nil
	}
	// The base back-fill: a record with no base learns it even if its state did not change.
	if cur.Base == "" && f.Base != "" && prRefOK(f.Base) {
		cur.Base = f.Base
		if fixPRFinal(cur.State) || cur.State == f.State {
			s.fixPRs[cur.ID] = cur
			return Result{FixPRs: []FixPR{cur}}, nil // a cache fill: no event (design §3.4)
		}
	}
	if fixPRFinal(cur.State) || cur.State == f.State {
		return Result{}, nil
	}
	from := cur.State
	cur.State, cur.UpdatedAt = f.State, f.UpdatedAt
	s.fixPRs[cur.ID] = cur
	d := s.defects[cur.DefectKey]
	ref := cur.DefectKey
	if d != nil {
		ref = d.Ref()
	}
	evs := []Event{s.defectEventLocked(FixPRStateChanged, productID,
		fmt.Sprintf("pull request %s#%d of defect %s: %s → %s", cur.Repo, cur.Number, ref, from, cur.State), KindInfo,
		EventPayload{Task: cur.DefectKey, Rule: RuleFixPRPoll, To: cur.State, Reason: from + "→" + cur.State})}
	res := Result{FixPRs: []FixPR{cur}}
	// A record a retarget replaced, or one whose retarget is pending, updates itself and leaves the
	// defect alone (design §4.2); a merge while the retarget is pending lands the fix.
	replaced, pending := s.fixPRReplacedLocked(cur, d)
	switch {
	case replaced:
		// its own state only
	case pending && cur.State == FixPRMerged && d != nil && d.ProductID == productID:
		evs = append(evs, s.setDefectStateLocked(d, DefectStateFixed, RuleFixPRPoll, ""))
		d.BaseOverride = ""
		if t := s.taskByIDLocked(d.FixTask); t != nil && liveFixCard(t) {
			if blocked, err := s.resolveCardLocked(t, StatusBlocked, BlockSuperseded, RuleFixPRPoll); err == nil {
				evs = append(evs, blocked...)
			}
		}
		res.Defects = []Defect{d.Clone()}
	case pending:
		// a close or a draft/ready change while the retarget is pending: the defect is left alone
	// A close of a record the defect does not wait on (a duplicate, D-108) updates only itself;
	// a merge of any of its records still lands the fix.
	case d != nil && d.ProductID == productID && d.State == DefectStateFixing &&
		(cur.State != FixPRClosed || d.FixPR == "" || d.FixPR == cur.ID):
		switch cur.State {
		case FixPRMerged:
			evs = append(evs, s.setDefectStateLocked(d, DefectStateFixed, RuleFixPRPoll, ""))
			d.BaseOverride = ""
			res.Defects = []Defect{d.Clone()}
		case FixPRClosed:
			if d.Kind == DefectKindReview {
				// A review fix closed unmerged is done with (D-102 §7): no new generation.
				evs = append(evs, s.setDefectStateLocked(d, DefectStateClosed, ReviewFixClosed, ""))
				res.Defects = []Defect{d.Clone()}
				break
			}
			// A person-only second attempt: never an easy card, never automatic.
			d.Gen++
			d.BaseOverride = "" // any generation change the retarget did not cause ends its override
			d.Difficulty = "medium"
			evs = append(evs, s.setDefectStateLocked(d, DefectStateTriaged, RuleFixPRPoll, ""))
			_, planned := s.planDefectCardLocked(d, defectJobFix, StatusBlocked, BlockPRClosed, LabelDefectMedium)
			evs = append(evs, planned...)
			res.Defects = []Defect{d.Clone()}
		}
	}
	res.Floor, res.NewEvents = s.floor(), evs
	return res, nil
}

func (s *ArcadeStore) AdvanceFixPR(ctx context.Context, productID string, f FixPR) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.AdvanceFixPR(ctx, productID, f) })
}

func (readOnly) AdvanceFixPR(context.Context, string, FixPR) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// ExpireExcerpts empties the excerpt of every record last seen 30 days before
// now (§5.1). A silent field clear: no event.
func (s *MemStore) ExpireExcerpts(ctx context.Context, now int64) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res Result
	for _, d := range s.defects {
		// A unit defect's failing tests go with its excerpt (D-105 §7.5); UnitFiles stay.
		if (d.Excerpt != "" || d.UnitTests != "") && now-d.LastSeen >= defectExcerptDays*86400 {
			d.Excerpt, d.UnitTests = "", ""
			res.Defects = append(res.Defects, d.Clone())
		}
	}
	sort.Slice(res.Defects, func(i, j int) bool { return res.Defects[i].Key < res.Defects[j].Key })
	return res, nil
}

func (s *ArcadeStore) ExpireExcerpts(ctx context.Context, now int64) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.ExpireExcerpts(ctx, now) })
}

func (readOnly) ExpireExcerpts(context.Context, int64) (Result, error) {
	return Result{}, nil
}
