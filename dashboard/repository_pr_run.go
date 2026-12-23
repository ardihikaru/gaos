package main

import (
	"context"
	"errors"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Opening the pull request of a repository card (D-155, BR-81, docs/designs/repository-task-pr.md
// §3.4). A click stores a claim and answers; the work goes on in the background. Every step is stored
// before its first write to GitHub, and every result before the next step, so a second click, a retry
// or a restart finds what exists instead of doing it twice.

const (
	repoPRBudget  = 90 * time.Second
	repoPRReadFor = 25 * time.Second
	repoPRSave    = 8 * time.Second
)

var githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)

// repositoryPRs opens pull requests for repository cards. A nil one means that repository tasks are off.
type repositoryPRs struct {
	store    *ArcadeStore
	gh       *issuePRWriter
	allowed  map[string]bool
	reviewer string // GAOS_REPOSITORY_PR_REVIEWER; "" keeps the button away
	worker   checkoutReader
	tenant   string
	reads    changeReads
	pulls    pullStates
	// start starts the AI review of a pull request (server.startOwnReview); nil starts none.
	start func(ctx context.Context, productID, repo string, n int, actor string) error
	dueMu sync.Mutex
	due   map[string]watchDue
	wg    sync.WaitGroup // the background work, for tests
}

// repositoryReviewerFromEnv reads the reviewer's GitHub login. why says what is wrong with it.
func repositoryReviewerFromEnv() (login, why string) {
	login = strings.TrimPrefix(strings.TrimSpace(os.Getenv("GAOS_REPOSITORY_PR_REVIEWER")), "@")
	if login != "" && !githubLogin.MatchString(login) {
		return "", "GAOS_REPOSITORY_PR_REVIEWER is not a GitHub login; opening pull requests stays off"
	}
	return login, ""
}

func newRepositoryPRs(store Store, issues *repositoryIssueWriter) *repositoryPRs {
	arc, ok := store.(*ArcadeStore)
	if !ok || issues == nil {
		return nil
	}
	ad, ok := arc.proj.adapter.(*AIMAdapter)
	if !ok {
		return nil
	}
	login, why := repositoryReviewerFromEnv()
	if why != "" {
		log.Print("repository pull requests: " + why)
	}
	return &repositoryPRs{store: arc, gh: &issuePRWriter{&ghWriter{c: issues.github}}, allowed: issues.allowed, reviewer: login, worker: ad, tenant: ad.Tenant}
}

func (d *repositoryPRs) place(c repositoryCard) checkoutPlace {
	vendor := c.Provider
	if vendor == "" {
		vendor = repositoryProvider()
	}
	return checkoutPlace{Vendor: vendor, Workspace: repositoryWorkspace(d.tenant, c.Batch.Product, c.Entry.Card), Commit: c.Entry.Commit}
}

// change prepares the card's change. A click never uses a kept result.
func (d *repositoryPRs) change(ctx context.Context, c repositoryCard, click, again bool) (repositoryChange, error) {
	return d.reads.get(ctx, c.Entry.Card+"/"+itoa(c.Attempt), click, again, func(ctx context.Context) (repositoryChange, error) {
		return prepareRepositoryChange(ctx, d.worker, d.gh, d.place(c), c.Entry.Repository, c.Entry.Branch)
	})
}

// ---------------------------------------------------------------- the claim

var errRepoPRBusy = errors.New("the pull request is being opened")

// claim stores a click and starts its work. Only one click at a time can win.
func (d *repositoryPRs) claim(ctx context.Context, c repositoryCard, seen, actor string) error {
	if d.reviewer == "" {
		return reject("Opening pull requests is not set up: GAOS_REPOSITORY_PR_REVIEWER is empty.")
	}
	now, old := time.Now().Unix(), c.Entry.PR
	if old.busy(now) {
		return errRepoPRBusy
	}
	author, err := d.gh.w.selfLogin(ctx)
	if err != nil {
		return reject(repoPRSentence(failCode(ghFail(err)), c.Entry.Repository, "", d.reviewer))
	}
	if strings.EqualFold(author, d.reviewer) {
		return reject("The author and the reviewer are the same account.")
	}
	next, err := d.plan(ctx, c, old, seen)
	if err != nil {
		return err
	}
	next.FailText = ""
	next.State, next.Fail, next.Claim, next.Author, next.Reviewer = repoPRWorking, "", randomRepositoryRequest(), author, d.reviewer
	if next.By == "" {
		next.By = actor
	}
	next.Retried = ""
	if actor != next.By {
		next.Retried = actor
	}
	held := ""
	if old != nil {
		held = old.Claim
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), repoPRSave)
	defer cancel()
	switch err := d.store.enterRepositoryPR(save, c, held, next, d.allowed); {
	case errors.Is(err, errRepositoryClaim):
		return errRepoPRBusy
	case errors.Is(err, errRepositoryPRNow):
		return reject("The card must be in Review, and its repository enabled, to open a pull request.")
	case err != nil:
		return errors.New("the click could not be stored: " + errClass(err))
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), repoPRBudget)
		defer cancel()
		d.work(work, c, next, seen)
	}()
	return nil
}

// plan decides where a click starts: at the check, at the step that failed, or only at the reviewer.
func (d *repositoryPRs) plan(ctx context.Context, c repositoryCard, old *repositoryPR, seen string) (repositoryPR, error) {
	if old == nil {
		return repositoryPR{Step: stepCheck, Round: 1, Attempt: c.Attempt}, nil
	}
	next := *old
	if seen == seenReview && old.Number > 0 {
		next.Step = stepLabel // a pull request from before D-156 has no label yet
	}
	if old.Number > 0 {
		f, err := d.pulls.read(ctx, d.gh, c, true)
		state := f.State
		switch {
		case afterPull(next.Step) && (err != nil || state == "open"):
			return next, nil
		case err != nil:
			return next, reject("GitHub could not be asked about pull request #" + itoa(old.Number) + ". Try again.")
		case state != FixPRClosed || old.Attempt == c.Attempt:
			return next, reject("Pull request #" + itoa(old.Number) + " exists already.")
		}
	} else if old.Commit != "" && old.Attempt == c.Attempt {
		if seen != old.Digest {
			return next, reject(repoPRSentence("files-changed", "", "", ""))
		}
		if old.Step == stepCheck || old.Step == stepCommit {
			next.Step = stepBranch
		}
		return next, nil
	}
	fresh := repositoryPR{Step: stepCheck, Round: max(old.Round, 1), Attempt: c.Attempt, Branch: old.Branch}
	if old.branchBegun() {
		fresh.Round++
	}
	if fresh.Round > repoPRMaxRounds {
		return next, reject(repoPRSentence("too-many-rounds", "", "", ""))
	}
	return fresh, nil
}

// ---------------------------------------------------------------- the work

func failCode(err error) string {
	var e *repoPRError
	switch {
	case errors.As(err, &e):
		return e.Code
	case errors.Is(err, errRepositoryPRNow):
		return "not-allowed-now"
	}
	return "no-answer"
}

// repoPRWork is one click's work: the record as last stored, and what stores it.
type repoPRWork struct {
	*repositoryPRs
	ctx context.Context
	c   repositoryCard
	pr  repositoryPR
}

// errRepoPRStop ends the work without another word: the record belongs to another click by now, or it
// cannot be stored, and then nothing may be written to GitHub either.
var errRepoPRStop = errors.New("stop")

func (w *repoPRWork) save(f func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), repoPRSave)
	defer cancel()
	switch err := f(ctx); {
	case err == nil, errors.Is(err, errRepositoryPRNow):
		return err
	case errors.Is(err, errRepositoryClaim):
		return errRepoPRStop
	default:
		log.Printf("repository pull request %s: the record could not be stored: %s", w.c.Entry.Card, errClass(err))
		return &repoPRError{Code: "interrupted"}
	}
}

// enter stores the step before its first write. A time that is over stops here.
func (w *repoPRWork) enter(step string) error {
	if w.ctx.Err() != nil {
		return &repoPRError{Code: "no-answer"}
	}
	w.pr.Step = step
	return w.save(func(ctx context.Context) error {
		return w.store.enterRepositoryPR(ctx, w.c, w.pr.Claim, w.pr, w.allowed)
	})
}

func (w *repoPRWork) record() error {
	return w.save(func(ctx context.Context) error { return w.store.recordRepositoryPR(ctx, w.c, w.pr) })
}

func (d *repositoryPRs) work(ctx context.Context, c repositoryCard, pr repositoryPR, seen string) {
	w := &repoPRWork{repositoryPRs: d, ctx: ctx, c: c, pr: pr}
	err := w.steps(seen)
	d.pulls.forget(c.Entry.Repository, w.pr.Number)
	if errors.Is(err, errRepoPRStop) {
		return
	}
	w.pr.State, w.pr.Fail = repoPROpen, ""
	if err == nil {
		w.pr.Step = ""
	} else {
		w.pr.Fail = failCode(err)
		var own *repoPRError
		if errors.As(err, &own) && own.Code == codeNotStarted {
			w.pr.FailText = own.Text
		}
		if w.pr.Number < 1 {
			w.pr.State = repoPRFailed
		}
		log.Printf("repository pull request %s: stopped at %s: %s", c.Entry.Card, w.pr.Step, w.pr.Fail)
	}
	_ = w.record() // when this fails too, the record reads as interrupted after two minutes
}

func (w *repoPRWork) steps(seen string) error {
	repo, issue, title := w.c.Entry.Repository, w.c.Entry.Issue, w.c.Title
	if w.pr.Step == stepCheck {
		adopted, err := w.check(seen)
		if err != nil {
			return err
		}
		if adopted {
			return w.after()
		}
	}
	if w.pr.Step == stepBranch || w.pr.Step == stepCommit {
		if err := w.enter(stepBranch); err != nil {
			return err
		}
		if err := w.stillAllowed(); err != nil {
			return err
		}
		link, err := w.gh.makeBranch(w.ctx, branchPlan{Repo: repo, Name: w.pr.Branch, Commit: w.pr.Commit, Source: w.c.Entry.Branch, Issue: issue})
		if err != nil {
			return err
		}
		if link != "unknown" || w.pr.Link == "" {
			w.pr.Link = link
		}
		if err := w.record(); err != nil {
			return err
		}
	}
	if !afterPull(w.pr.Step) {
		if err := w.enter(stepPull); err != nil {
			return err
		}
		found, ok, err := w.gh.pullFrom(w.ctx, repo, w.pr.Branch, w.pr.Author)
		if err != nil {
			return err
		}
		if ok {
			w.pr.Number = found.Number
			if found.State == "open" {
				w.pr.Step = stepLabel
			}
			if err := w.record(); err != nil {
				return err
			}
			if found.State != "open" {
				return nil // the page says that it was closed
			}
			return w.after()
		}
		body, err := w.body(repo, issue)
		if err != nil {
			return err
		}
		if w.pr.Number, err = w.gh.openPull(w.ctx, repo, repositoryPRTitle(title), w.pr.Branch, w.c.Entry.Branch, body); err != nil {
			return err
		}
		w.pr.Step = stepLabel // with the number, so a stop here still asks for the review
		if err := w.record(); err != nil {
			return err
		}
	}
	return w.after()
}

// check looks for a pull request that is open already, reads the files again and makes the commit.
func (w *repoPRWork) check(seen string) (adopted bool, err error) {
	repo, issue, title := w.c.Entry.Repository, w.c.Entry.Issue, w.c.Title
	names := []string{repositoryPRBranch(issue, title, w.pr.Round)}
	if w.pr.Branch != "" && w.pr.Branch != names[0] {
		names = append(names, w.pr.Branch)
	} else if w.pr.Branch == "" { // no record: an older GAOS may have dropped it
		for r := 2; r <= repoPRMaxRounds; r++ {
			names = append(names, repositoryPRBranch(issue, title, r))
		}
	}
	for i, name := range names {
		pr, ok, err := w.gh.pullFrom(w.ctx, repo, name, w.pr.Author)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		if pr.State == "open" {
			w.pr.Number, w.pr.Branch, w.pr.Commit, w.pr.Author = pr.Number, name, pr.Head.SHA, pr.User.Login
			w.pr.Attempt, w.pr.Files, w.pr.Digest, w.pr.Link = 0, nil, "", "unknown"
			if old := w.c.Entry.PR; old != nil && old.Branch == name {
				w.pr.Attempt, w.pr.Files, w.pr.Digest, w.pr.Link = old.Attempt, old.Files, old.Digest, old.Link
			}
			w.pr.Step = stepLabel
			return true, w.record()
		}
		if w.pr.Branch == "" && i+2 > w.pr.Round { // a closed one of a lost record: go past its branch
			w.pr.Round = i + 2
		}
	}
	if w.pr.Round > repoPRMaxRounds {
		return false, &repoPRError{Code: "too-many-rounds"}
	}
	c, err := w.change(w.ctx, w.c, true, false)
	switch {
	case err != nil:
		return false, err
	case len(c.Files) > 0 && !c.Sendable():
		return false, &repoPRError{Code: "change-refused"}
	case c.Digest == "" || c.Digest != seen:
		return false, &repoPRError{Code: "files-changed"}
	}
	w.pr.Branch, w.pr.Digest, w.pr.Files, w.pr.Link = repositoryPRBranch(issue, title, w.pr.Round), c.Digest, nil, ""
	for _, f := range c.Files {
		w.pr.Files = append(w.pr.Files, repositoryPRFile{Kind: f.Kind, Path: f.Path, Mode: f.Kind == changeChanged && c.base[f.Path].Mode != f.Mode})
	}
	if err := w.enter(stepCommit); err != nil {
		return false, err
	}
	if w.pr.Commit, err = w.gh.makeCommit(w.ctx, repo, repositoryPRTitle(title)+"\n\nRefs #"+itoa(issue), c); err != nil {
		return false, err
	}
	return false, w.record()
}

// stillAllowed repeats, before a write that could start CI, that the repository is private and has none.
func (w *repoPRWork) stillAllowed() error {
	_, refused, err := w.gh.mayPublish(w.ctx, w.c.Entry.Repository, w.c.Entry.Branch, nil)
	if err == nil && refused != "" {
		err = &repoPRError{Code: "change-refused"}
	}
	return err
}

func (w *repoPRWork) body(repo string, issue int) (string, error) {
	def, refused, err := w.gh.mayPublish(w.ctx, repo, w.c.Entry.Branch, nil)
	if err != nil {
		return "", err
	}
	if refused != "" {
		return "", &repoPRError{Code: "change-refused"}
	}
	files, err := w.gh.tree(w.ctx, repo, w.c.Entry.Commit)
	if err != nil {
		return "", err
	}
	var template []byte
	if n, ok := templateNode(files); ok {
		if template, err = w.gh.blob(w.ctx, repo, n.SHA); err != nil {
			return "", err
		}
	}
	return repositoryPRBody(string(template), def == w.c.Entry.Branch, issue, w.pr.Files), nil
}

// after does what follows the pull request, from the record's step on: the label, the reviewer, and the AI
// review, which GAOS starts itself. Doing one of them twice changes nothing.
func (w *repoPRWork) after() error {
	repo, n := w.c.Entry.Repository, w.pr.Number
	if w.pr.Step == stepLabel {
		if err := w.enter(stepLabel); err != nil {
			return err
		}
		if err := w.gh.addLabel(w.ctx, repo, n); err != nil {
			return err
		}
		// D-158: the issue gets it too. The pull request's own label is the one that counts, so a refusal here
		// stops nothing.
		if err := w.gh.addLabel(w.ctx, repo, w.c.Entry.Issue); err != nil {
			log.Printf("repository pull request: the issue of %s#%d got no label: %s", repo, n, errClass(err))
		}
		w.pr.Step = stepReviewer
	}
	if w.pr.Step == stepReviewer {
		if err := w.enter(stepReviewer); err != nil {
			return err
		}
		if err := w.gh.askReview(w.ctx, repo, n, w.pr.Reviewer); err != nil {
			return err
		}
		w.pr.Step = stepStart
	}
	if err := w.enter(stepStart); err != nil {
		return err
	}
	if w.start == nil {
		return nil
	}
	// A time of its own, which begins with the step that was just stored.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), repoPRBudget)
	defer cancel()
	if err := w.start(ctx, w.c.Batch.Product, repo, n, w.pr.actor()); err != nil {
		return &repoPRError{Code: codeNotStarted, Text: firstN(err.Error(), 300)}
	}
	return nil
}

const (
	// codeNotStarted is a review that did not start; the record keeps the reason in words.
	codeNotStarted = "review-not-started"
	// seenReview, in place of a digest, is a click on Review now.
	seenReview = "review"
)

// ---------------------------------------------------------------- the kept results

const (
	readsKept   = 60 * time.Second
	readsFailed = 10 * time.Second
	readsAtOnce = 2
)

// changeReads runs at most one preparation per card and two in all. Requests for the same card share
// one read; a click always reads anew, and goes before reads that wait.
type changeReads struct {
	mu      sync.Mutex
	kept    map[string]*changeRead
	running int
	clicks  int
	free    chan struct{} // closed and replaced when a place is free
}

type changeRead struct {
	done   chan struct{}
	at     time.Time
	change repositoryChange
	err    error
}

func (r *changeReads) get(ctx context.Context, key string, click, again bool, read func(context.Context) (repositoryChange, error)) (repositoryChange, error) {
	for {
		r.mu.Lock()
		if r.kept == nil {
			r.kept, r.free = map[string]*changeRead{}, make(chan struct{})
		}
		for k, e := range r.kept {
			if !e.at.IsZero() && time.Since(e.at) > readsKept {
				delete(r.kept, k)
			}
		}
		e := r.kept[key]
		going := e != nil && e.at.IsZero()
		if e != nil && !going && (click || again || e.err != nil && time.Since(e.at) > readsFailed) {
			e = nil
		}
		if e == nil {
			e = &changeRead{done: make(chan struct{})}
			r.kept[key] = e
			go r.run(context.WithoutCancel(ctx), e, click, read)
			click = false // this one is new enough
		}
		r.mu.Unlock()
		select {
		case <-e.done:
		case <-ctx.Done():
			return repositoryChange{}, &repoPRError{Code: "no-answer"}
		}
		if click && going {
			continue // it began before the click
		}
		return e.change, e.err
	}
}

func (r *changeReads) run(ctx context.Context, e *changeRead, click bool, read func(context.Context) (repositoryChange, error)) {
	ctx, cancel := context.WithTimeout(ctx, repoPRReadFor)
	defer cancel()
	change, err := repositoryChange{}, error(workerUnread("Other cards are being read. Read again in a moment."))
	if r.enter(ctx, click) {
		change, err = read(ctx)
		r.leave()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e.change, e.err, e.at = change, err, time.Now()
	close(e.done)
}

// enter waits for a place; leave gives it back.
func (r *changeReads) enter(ctx context.Context, click bool) bool {
	r.mu.Lock()
	if click {
		r.clicks++
		defer func() { // a read that let this click pass looks again
			r.mu.Lock()
			defer r.mu.Unlock()
			r.clicks--
			close(r.free)
			r.free = make(chan struct{})
		}()
	}
	for r.running >= readsAtOnce || !click && r.clicks > 0 {
		free := r.free
		r.mu.Unlock()
		select {
		case <-free:
		case <-ctx.Done():
			return false
		}
		r.mu.Lock()
	}
	r.running++
	r.mu.Unlock()
	return true
}

func (r *changeReads) leave() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.running--
	close(r.free)
	r.free = make(chan struct{})
}
