package main

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// When a repository card's pull request may be merged, and the watch that notices it (D-156, BR-82,
// docs/designs/merge-ok.md §3.4). GitHub is read with the issue token's client, which can see its own
// pull request, so the review token's quota stays for the reviews.

// pullFacts is one read of a pull request.
type pullFacts struct {
	PR    ghPR
	State string // "open", FixPRMerged or FixPRClosed
	Asked string // a person's request for changes: "" not read, "no", "yes", "many" (too many to read)
	at    time.Time
}

// Why a pull request is not in Merge OK. whyUnknown changes nothing that is stored.
const (
	whyUnknown  = "unknown"
	whyGone     = "gone" // merged or closed
	whyCard     = "card" // the card is not in Review, or a run is going on
	whyRerun    = "rerun"
	whyAdopted  = "adopted"
	whyCommits  = "commits"
	whyDraft    = "draft"
	whyBase     = "base"
	whyVerdict  = "verdict"
	whyConflict = "conflict"
	whyRules    = "rules"
	whyBehind   = "behind"
	whyChecks   = "checks"
	whyAsked    = "asked"
	whyMany     = "many"
)

// mergeWhy is the first reason that keeps the card out of Merge OK, "" for none (§3.4).
func mergeWhy(c repositoryCard, f pullFacts) string {
	pr := c.Entry.PR
	repo := c.Entry.Repository
	switch {
	case pr == nil || pr.Number < 1 || f.State != "open":
		return whyGone
	case pr.Attempt == 0:
		return whyAdopted
	case pr.Attempt != c.Attempt:
		return whyRerun
	case !c.Review:
		return whyCard
	case pr.Commit == "" || f.PR.Head.SHA != pr.Commit || f.PR.Head.Ref != pr.Branch || !strings.EqualFold(f.PR.Head.Repo.FullName, repo):
		return whyCommits
	case !c.Reviewed || pr.Review == nil || pr.Review.Verdict != verdictClean || pr.Review.Commit != pr.Commit:
		return whyVerdict
	case f.PR.Draft:
		return whyDraft
	case f.PR.Base.Ref != c.Entry.Branch || !strings.EqualFold(f.PR.Base.Repo.FullName, repo):
		return whyBase
	case f.PR.Mergeable == nil:
		return whyUnknown
	case !*f.PR.Mergeable:
		return whyConflict
	}
	switch f.PR.MergeableState {
	case "clean", "has_hooks":
	case "dirty":
		return whyConflict
	case "behind":
		return whyBehind
	case "unstable":
		return whyChecks
	case "unknown", "":
		return whyUnknown
	default:
		return whyRules
	}
	switch f.Asked {
	case "no":
		return ""
	case "yes":
		return whyAsked
	case "many":
		return whyMany
	}
	return whyUnknown
}

// whySentence is what the operator reads of a reason that GitHub gives.
func whySentence(why, base, actual string) string {
	switch why {
	case whyDraft:
		return "It is a draft."
	case whyBase:
		return "It goes into " + actual + ", not into " + base + "."
	case whyConflict:
		return "It conflicts with " + base + "."
	case whyRules:
		return "GitHub's rules block it."
	case whyBehind:
		return "It is behind " + base + "."
	case whyChecks:
		return "Checks on GitHub failed or are still running."
	case whyAsked:
		return "A reviewer asked for changes."
	case whyMany:
		return "It has too many reviews to read."
	case whyCommits:
		return "This pull request has commits that GAOS did not make. Merge it on GitHub."
	case whyUnknown:
		return "GitHub is still checking whether it can be merged. Try again in a minute."
	case whyVerdict:
		return "The AI review of this commit is not clean."
	}
	return "The card or its pull request changed. Look at it again."
}

// changesAsked reads whether a person's request for changes stands. A plain comment does not lift one.
func changesAsked(reviews []ghReviewRead) string {
	if len(reviews) >= ghListMax {
		return "many"
	}
	last := map[string]string{}
	for _, r := range reviews { // GitHub lists the oldest first
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			last[strings.ToLower(r.User.Login)] = r.State
		}
	}
	for _, s := range last {
		if s == "CHANGES_REQUESTED" {
			return "yes"
		}
	}
	return "no"
}

// ---------------------------------------------------------------- the kept reads

const pullFactsKept = 30 * time.Second

// pullStates keeps each pull request's last read for 30 s, for the sheet; a click reads anew.
type pullStates struct {
	mu   sync.Mutex
	kept map[string]pullFacts
}

// read reads the card's pull request, and its reviews when only they are missing for Merge OK.
func (p *pullStates) read(ctx context.Context, gh *issuePRWriter, c repositoryCard, fresh bool) (pullFacts, error) {
	repo, n := c.Entry.Repository, c.Entry.PR.Number
	key := aiPRRef(repo, n)
	p.mu.Lock()
	got, ok := p.kept[key]
	p.mu.Unlock()
	if ok && !fresh && time.Since(got.at) < pullFactsKept {
		if got.Asked != "" || mergeWhy(c, withAsked(got)) != "" {
			return got, nil
		}
	}
	f, err := gh.pullFacts(ctx, repo, n)
	if err != nil {
		return pullFacts{}, err
	}
	if mergeWhy(c, withAsked(f)) == "" {
		owner, name := splitRepo(repo)
		reviews, err := gh.w.c.pullReviews(ctx, owner, name, n)
		if err != nil {
			return pullFacts{}, ghFail(err)
		}
		f.Asked = changesAsked(reviews)
	}
	f.at = time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.kept == nil || len(p.kept) > 500 {
		p.kept = map[string]pullFacts{}
	}
	p.kept[key] = f
	return f, nil
}

// withAsked is the read as if nobody had asked for changes: all but the reviews.
func withAsked(f pullFacts) pullFacts {
	f.Asked = "no"
	return f
}

func (p *pullStates) forget(repo string, n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.kept, aiPRRef(repo, n))
}

// ---------------------------------------------------------------- the watch

const (
	watchAtOnce = 10
	watchFast   = time.Minute
	watchSlow   = 5 * time.Minute
	watchFresh  = int64(3600) // seconds after the record's last change in which it is read fast
)

type watchDue struct {
	at    time.Time
	fails int
}

// watch reads the pull requests that are due and stores what changed. The pull-request poller calls it on
// every pass.
func (d *repositoryPRs) watch(ctx context.Context, now time.Time) {
	if d == nil {
		return
	}
	cards := d.store.watchedRepositoryCards(now.Unix())
	d.dueMu.Lock()
	if d.due == nil {
		d.due = map[string]watchDue{}
	}
	live := map[string]bool{}
	var todo []repositoryCard
	for _, c := range cards {
		live[c.Entry.Card] = true
		if !now.Before(d.due[c.Entry.Card].at) {
			todo = append(todo, c)
		}
	}
	for id := range d.due {
		if !live[id] {
			delete(d.due, id)
		}
	}
	sort.SliceStable(todo, func(i, j int) bool { return d.due[todo[i].Entry.Card].at.Before(d.due[todo[j].Entry.Card].at) })
	d.dueMu.Unlock()
	for _, c := range todo[:min(len(todo), watchAtOnce)] {
		if ctx.Err() != nil {
			return
		}
		err := d.look(ctx, c)
		wait := watchSlow
		if now.Unix()-c.Entry.PR.At < watchFresh {
			wait = watchFast
		}
		d.dueMu.Lock()
		w := d.due[c.Entry.Card]
		if w.fails++; err == nil {
			w.fails = 0
		}
		w.at = now.Add(min(wait<<min(w.fails, 6), fixPRBackoffCap))
		d.due[c.Entry.Card] = w
		d.dueMu.Unlock()
		if err != nil {
			log.Printf("repository pull request %s: the watch failed: %s", c.Entry.Card, failCode(err))
		}
	}
}

// dueNow lets the next pass read the card.
func (d *repositoryPRs) dueNow(card string) {
	d.dueMu.Lock()
	defer d.dueMu.Unlock()
	if w, ok := d.due[card]; ok && w.fails == 0 {
		delete(d.due, card)
	}
}

// look reads one pull request and stores a change: Merge OK gained or lost, or the merge.
func (d *repositoryPRs) look(ctx context.Context, c repositoryCard) error {
	f, err := d.pulls.read(ctx, d.gh, c, true)
	if err != nil {
		return err
	}
	return d.settle(ctx, c, f)
}

// settle stores what a read says, unless a click is working on the record.
func (d *repositoryPRs) settle(ctx context.Context, c repositoryCard, f pullFacts) error {
	if f.State == FixPRMerged {
		return d.merged(ctx, c, "", f)
	}
	number := c.Entry.PR.Number
	err := d.store.patchRepositoryPR(ctx, c, func(now repositoryCard, pr *repositoryPR) (patch, error) {
		if pr.busy(time.Now().Unix()) || pr.Number != number {
			return patchNothing, nil
		}
		changed := patchNothing
		if pr.Step == stepMerge { // an interrupted merge that did not happen
			pr.State, pr.Step, pr.Fail, pr.FailText = repoPROpen, "", "merge-stopped", "GAOS was interrupted before the merge."
			changed = patchRecord
		}
		if pr.MergeBy != "" { // the click ended without a merge, so a later merge is not its own
			pr.MergeBy, pr.MergeAs, changed = "", "", patchRecord
		}
		ok := ""
		switch mergeWhy(now, f) {
		case whyUnknown:
			return changed, nil
		case "":
			ok = pr.Commit
		}
		if pr.OK != ok {
			pr.OK, changed = ok, patchRecord
		}
		return changed, nil
	})
	return err
}

// merged records a merge and finishes the card. claim is the click's own, "" for the watch. Who clicked is
// named only when the account that merged is the one GAOS merges with.
func (d *repositoryPRs) merged(ctx context.Context, c repositoryCard, claim string, f pullFacts) error {
	number := c.Entry.PR.Number
	return d.store.patchRepositoryPR(ctx, c, func(now repositoryCard, pr *repositoryPR) (patch, error) {
		if pr.Number != number || pr.Merged != nil || (pr.busy(time.Now().Unix()) && pr.Claim != claim) {
			return patchNothing, nil
		}
		m := &repoPRMerged{At: time.Now().Unix(), Commit: f.PR.MergeCommitSHA, Login: f.PR.MergedBy.Login}
		if pr.MergeBy != "" && strings.EqualFold(m.Login, pr.MergeAs) {
			m.By = pr.MergeBy
		}
		pr.Merged, pr.OK, pr.State, pr.Step, pr.Fail, pr.FailText = m, "", repoPROpen, "", "", ""
		if now.Status == StatusReview && now.Review && pr.Attempt > 0 && pr.Attempt == now.Attempt {
			return patchDone, nil
		}
		return patchRecord, nil
	})
}

// ---------------------------------------------------------------- the merge

// claimMerge stores a click on Merge and starts the work. head is the commit the operator was shown.
func (d *repositoryPRs) claimMerge(ctx context.Context, c repositoryCard, head, actor string) error {
	login, err := d.gh.w.selfLogin(ctx)
	if err != nil {
		return reject(repoPRSentence(failCode(ghFail(err)), c.Entry.Repository, "", d.reviewer))
	}
	claim := randomRepositoryRequest()
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), repoPRSave)
	defer cancel()
	err = d.store.patchRepositoryPR(save, c, func(now repositoryCard, pr *repositoryPR) (patch, error) {
		switch {
		case pr.busy(time.Now().Unix()):
			return patchNothing, errRepoPRBusy
		case head == "" || pr.OK == "" || pr.OK != head || pr.Commit != head || pr.Merged != nil || !now.Review || pr.Attempt != now.Attempt || !now.allowed(d.allowed):
			return patchNothing, reject("This pull request can no longer be merged from here. Look at it again.")
		}
		pr.State, pr.Step, pr.Fail, pr.FailText, pr.Claim = repoPRWorking, stepMerge, "", "", claim
		pr.MergeBy, pr.MergeAs = actor, login
		c = now
		kept := *pr
		c.Entry.PR = &kept
		return patchRecord, nil
	})
	if err != nil {
		return err
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), repoPRBudget)
		defer cancel()
		d.merge(work, c, head)
	}()
	return nil
}

func (d *repositoryPRs) merge(ctx context.Context, c repositoryCard, head string) {
	defer d.pulls.forget(c.Entry.Repository, c.Entry.PR.Number)
	claim := c.Entry.PR.Claim
	code, text, lost := d.sendMerge(ctx, c, head)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*repoPRSave)
	defer cancel()
	if code != "" { // also after a refusal: an answer may have been lost, and the merge done
		if f, err := d.gh.pullFacts(save, c.Entry.Repository, c.Entry.PR.Number); err != nil {
			lost = true
		} else if f.State == FixPRMerged {
			code = ""
		}
	}
	var err error
	if code == "" {
		var f pullFacts
		if f, err = d.gh.pullFacts(save, c.Entry.Repository, c.Entry.PR.Number); err != nil || f.State != FixPRMerged {
			// GitHub said yes; it names the account later than it merges at times.
			f.State, f.PR.MergedBy.Login = FixPRMerged, c.Entry.PR.MergeAs
		}
		err = d.merged(save, c, claim, f)
	} else {
		log.Printf("repository pull request %s: the merge stopped: %s", c.Entry.Card, code)
		err = d.store.patchRepositoryPR(save, c, func(_ repositoryCard, pr *repositoryPR) (patch, error) {
			if pr.Claim != claim {
				return patchNothing, nil
			}
			pr.State, pr.Step, pr.Fail, pr.FailText = repoPROpen, "", code, text
			if !lost {
				pr.MergeBy, pr.MergeAs = "", ""
			}
			return patchRecord, nil
		})
	}
	if err != nil { // the record reads as interrupted after two minutes, and the watch looks again
		log.Printf("repository pull request %s: the merge could not be recorded: %s", c.Entry.Card, errClass(err))
	}
}

// sendMerge checks everything again and merges. code is "" when GitHub merged; lost says that it may have.
func (d *repositoryPRs) sendMerge(ctx context.Context, c repositoryCard, head string) (code, text string, lost bool) {
	repo, pr := c.Entry.Repository, c.Entry.PR
	say := func(err error) string { return repoPRSentence(failCode(err), repo, pr.Branch, pr.Reviewer) }
	f, err := d.pulls.read(ctx, d.gh, c, true)
	if err != nil {
		return "merge-unread", say(err), false
	}
	if why := mergeWhy(c, f); why != "" {
		return "merge-" + why, whySentence(why, c.Entry.Branch, f.PR.Base.Ref), false
	}
	if _, refused, err := d.gh.mayPublish(ctx, repo, c.Entry.Branch, nil); err != nil {
		return "merge-unread", say(err), false
	} else if refused != "" {
		return "merge-refused", refused, false
	}
	err = d.gh.mergePull(ctx, repo, pr.Number, pr.Branch, head)
	var own *repoPRError
	switch {
	case err == nil:
		return "", "", false
	case errors.As(err, &own) && own.Text != "":
		return own.Code, own.Text, false
	}
	return "merge-" + failCode(err), say(err), failCode(err) == "no-answer"
}
