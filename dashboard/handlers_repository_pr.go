package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The Result section of a repository card's timing sheet and the click that opens its pull request
// (D-155, BR-81, docs/designs/repository-task-pr.md §2, §3.7, §3.8).

// ResultView is the section as the page shows it.
type ResultView struct {
	Key, URL, PostURL string
	OOB               bool
	Shown             bool // false: an empty place holder
	Load, Poll        bool // asks for itself: at once, or every 2 s
	Before, After     []string
	PullURL, PullSays string
	Pull              int
	Files             []ResultFile
	Button, Seen      string
	Disabled, Again   bool   // Again: the button only reads
	Say               string // for the live region, when the state is new to the page

	// D-156: what the review and the merge say, below the rest, and the Merge button. Head is the commit
	// the operator is shown; CardURL the review card that a person must look at.
	Merge, MergeURL, Head string
	Last                  []string
	FilesURL, CardURL     string
	ProposalsURL          string
}

type ResultFile struct{ Sign, Path, Kind, Refused string }

var changeSigns = map[string]string{changeNew: "+", changeChanged: "~", changeDeleted: "−"}

func resultFile(kind, path, refused string) ResultFile {
	return ResultFile{Sign: changeSigns[kind], Path: path, Kind: kind, Refused: refused}
}

// resultPlace is the section before anything is read: empty, or a loading one. Nil for a card that is
// no repository card.
func (s *server) resultPlace(productID, taskID string, oob bool) *ResultView {
	if s.repositoryPRs == nil {
		return nil
	}
	c, ok := s.repositoryPRs.store.repositoryCard(productID, taskID)
	if !ok {
		return nil
	}
	v := newResultView(productID, taskID)
	v.OOB = oob
	if c.Review || c.Entry.PR != nil {
		v.Shown, v.Load, v.Before = true, true, []string{"Reading the changed files…"}
		if c.Entry.PR != nil && c.Entry.PR.Number > 0 {
			v.Before = []string{"Reading the pull request…"}
		}
	}
	return v
}

func newResultView(productID, taskID string) *ResultView {
	tail := url.PathEscape(productID) + "/" + url.PathEscape(taskID)
	return &ResultView{Key: liveKey(productID, taskID), URL: "ui/repository-result/" + tail + "?was=",
		MergeURL: "products/" + url.PathEscape(productID) + "/board/cards/" + url.PathEscape(taskID) + "/merge",
		PostURL:  "products/" + url.PathEscape(productID) + "/board/cards/" + url.PathEscape(taskID) + "/pull-request"}
}

// resultState is what the section shows, by the first row of §2 that fits.
type resultState struct {
	c     repositoryCard
	admin bool
	now   int64
	setUp bool
	who   string // the reviewer

	review reviewOutcome // the AI review of the pull request
	waits  bool          // it waits for room on the board
	times  []string      // when the review ran (reviewTimes)
}

func (st resultState) act(v *ResultView, label string) {
	switch {
	case !st.setUp:
		v.After = append(v.After, "Opening pull requests is not set up: GAOS_REPOSITORY_PR_REVIEWER is empty.")
	case !st.admin:
		v.After = append(v.After, "Your account cannot open pull requests.")
	default:
		v.Button = label
	}
}

// recorded shows the rows that need only the record and the pull request's state on GitHub ("" when it
// could not be read). done is false when the change must be read.
func (st resultState) recorded(v *ResultView, facts pullFacts) (done bool) {
	pr, repo, state := st.c.Entry.PR, st.c.Entry.Repository, facts.State
	if pr == nil {
		return !st.c.Review
	}
	busy := pr.busy(st.now)
	why := repoPRSentence(pr.reason(), repo, pr.Branch, pr.Reviewer)
	if pr.State != repoPRWorking && pr.FailText != "" {
		why = pr.FailText
	}
	if pr.Merged != nil {
		state = FixPRMerged
	}
	if pr.Number > 0 {
		link := func(says string) { v.PullURL, v.Pull, v.PullSays = repositoryPullURL(repo, pr.Number), pr.Number, says }
		reran := pr.Attempt != st.c.Attempt
		switch {
		case state == FixPRMerged:
			link("was merged.")
			if pr.Merged != nil && pr.Merged.By != "" {
				link("was merged by " + pr.Merged.By + ".")
			}
			v.Last = append(v.Last, st.times...)
			return true
		case state == FixPRClosed && reran && st.c.Review && !busy:
			link("was closed.")
			if pr.Attempt > 0 {
				link("was closed. The card has run again since.")
			}
			return false
		case state == FixPRClosed && !busy:
			link("was closed. Reopen it on GitHub, or run the card again.")
			return true
		}
		if link("is open."); state == "" {
			link("was opened. GitHub could not be read now.")
		}
		v.After = append(v.After, "Branch "+pr.Branch+". Opened by "+pr.Author+", reviewer "+pr.Reviewer+".", st.issueSays(pr))
		switch {
		case pr.Attempt == 0:
			v.After = append(v.After, "It is not known which attempt its files come from.")
		case reran:
			v.After = append(v.After, "It holds the files of attempt "+itoa(pr.Attempt)+". Later changes are not in it.")
		}
		for _, f := range pr.Files {
			v.Files = append(v.Files, resultFile(f.Kind, f.Path, ""))
		}
		if len(pr.Files) > 0 {
			v.FilesURL = repositoryPullURL(repo, pr.Number) + "/files"
		}
		switch {
		case busy:
			v.After = append(v.After, upperFirst(repoPRStepText[pr.Step])+"…")
			v.Poll, v.Load, v.Disabled = true, true, true
			label := "Review now"
			if pr.Step == stepMerge {
				label = "Merge into " + st.c.Entry.Branch
			}
			st.act(v, label) // disabled: the work is going on
			return true
		case afterPull(pr.Step):
			v.After = append(v.After, stopped(pr.Step, why))
			v.Seen = seenReview
			st.act(v, "Try again")
		}
		v.Last = append(v.Last, st.times...)
		st.merging(v, facts)
		return true
	}
	for _, f := range pr.Files {
		v.Files = append(v.Files, resultFile(f.Kind, f.Path, ""))
	}
	halt := stopped(pr.Step, why)
	switch {
	case busy:
		v.Before = append(v.Before, "Opening the pull request: "+repoPRStepText[pr.Step]+"…")
		v.Poll, v.Load, v.Disabled = true, true, true
		st.act(v, "Open pull request")
	case !st.c.Review:
		v.Before, v.Files = append(v.Before, halt+" Move the card back to Review to continue."), nil
	case pr.Commit != "" && pr.Attempt == st.c.Attempt:
		v.Before, v.Seen = append(v.Before, halt), pr.Digest
		st.act(v, "Try again")
	default:
		v.Files = nil
		if pr.State != repoPROpen && pr.Attempt == st.c.Attempt {
			v.Before = append(v.Before, halt)
		}
		if pr.branchBegun() && pr.Attempt != st.c.Attempt {
			v.Before = append(v.Before, "The earlier branch "+pr.Branch+" is still on GitHub.")
		}
		return false
	}
	return true
}

func stopped(step, why string) string { return "Stopped while " + repoPRStepText[step] + ". " + why }

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// merging says how far an open pull request is from its merge: the rows 4 to 11 of
// docs/designs/merge-ok.md §2. The first that fits decides.
func (st resultState) merging(v *ResultView, facts pullFacts) {
	pr, base := st.c.Entry.PR, st.c.Entry.Branch
	say := func(lines ...string) { v.Last = append(v.Last, lines...) }
	why := mergeWhy(st.c, facts)
	switch why {
	case whyGone, whyCard, whyRerun:
		return // GitHub could not be read, the card is not in Review, or the lines above said it
	case whyAdopted:
		say("Merge it on GitHub.")
		return
	case whyCommits:
		say(whySentence(why, base, ""))
		return
	}
	if o := st.review; !o.Posted {
		switch {
		case o.Latest == nil && st.waits:
			say("The review waits for room on the board.")
		case o.Latest == nil, !o.Held && (o.Latest.Status == StatusFailed || o.Latest.Status == StatusBlocked):
			text := "The AI has not reviewed this pull request."
			if o.Latest != nil && o.Latest.BlockReason != "" {
				text += " Its card " + o.Latest.ID + " stopped: " + o.Latest.BlockReason + "."
			}
			say(text)
			if v.Button == "" {
				if st.act(v, "Review now"); v.Button != "" {
					v.Seen = seenReview
					say("Review now is one paid AI run.")
				}
			}
		case o.Held, o.Person, o.Latest.Status == StatusCanceled, !labelsAllowDispatch(o.Latest.Labels):
			say("A person must look at the review.")
			v.CardURL = "c/" + url.PathEscape(o.Latest.ID)
		case o.Latest.Status == StatusPending, o.Latest.Status == StatusReady, o.Latest.Status == StatusDeferred:
			say("The AI review has not started yet.")
		default:
			say("The AI is reviewing this pull request.")
		}
		return
	}
	if why == whyVerdict {
		verdict := ""
		if pr.Review != nil && pr.Review.Commit == pr.Commit {
			verdict = pr.Review.Verdict
		}
		if verdict == verdictClean {
			verdict = ""
		}
		if verdict == verdictFindings && prSeverityRank(st.review.Severity) <= prSeverityRank("none") {
			// What no policy covers is not posted (D-152), so GitHub's review reads as if nothing was found.
			say("The AI reported a problem that is not in its review on GitHub, because no coding policy covers it. High and critical ones are on the Policy proposals page.",
				"Read it first. You can merge on GitHub.")
			v.ProposalsURL = "proposals"
			return
		}
		say(verdictSentence(verdict, st.review.Severity) + " Read it on GitHub. You can merge it there.")
		return
	}
	say("The AI found no issues in commit " + firstN(pr.Commit, 7) + ".")
	if pr.FailText != "" && !afterPull(pr.Step) {
		say("The merge was stopped. " + pr.FailText)
	}
	if why != "" {
		if s := whySentence(why, base, facts.PR.Base.Ref); s != pr.FailText {
			say(s)
		}
		return
	}
	closes := "closes issue #" + itoa(st.c.Entry.Issue) + "."
	if strings.Contains(facts.PR.Body, "Closes #"+itoa(st.c.Entry.Issue)) {
		closes = " and " + closes
	} else {
		closes = ". Issue #" + itoa(st.c.Entry.Issue) + " must be closed by hand."
	}
	say("Look at the files yourself, then merge.", "Merging adds a merge commit to "+base+closes+" The branch stays.")
	if !st.admin {
		say("Your account cannot merge pull requests.")
		return
	}
	v.Merge, v.Head = "Merge into "+base, pr.Commit
}

func (st resultState) issueSays(pr *repositoryPR) string {
	text := map[string]string{"linked": "The branch is linked to issue #" + itoa(st.c.Entry.Issue) + ".",
		"refused": "GitHub refused to link the branch to the issue."}[pr.Link]
	if text == "" {
		text = "It is not known whether the branch is linked to the issue."
	}
	return text
}

// changed shows the change that was just read, and the button when it may be sent.
func (st resultState) changed(v *ResultView, c repositoryChange, err error) {
	if err != nil {
		var e *repoPRError
		text := ""
		if errors.As(err, &e) {
			text = e.Text
		}
		if text == "" {
			text = repoPRSentence(failCode(err), st.c.Entry.Repository, "", "")
		}
		v.After = append(v.After, "The changed files could not be read. "+text)
		v.Button, v.Again = "Read again", true
		return
	}
	for _, f := range c.Files {
		path := f.Path
		if f.Hidden {
			path = "(name not shown)"
		}
		v.Files = append(v.Files, resultFile(f.Kind, stripBidi(path), f.Refused))
	}
	if c.More > 0 {
		v.After = append(v.After, "And "+itoa(c.More)+" more.")
	}
	if n := c.IgnoredCount; n > 0 {
		show := c.Ignored[:min(len(c.Ignored), 5)]
		for i := range show {
			if why, hide := refusedPath(strings.TrimSuffix(show[i], "/")); hide && why != "" {
				show = nil
				break
			}
		}
		what := " ignored paths are left out"
		if n == 1 {
			what = " ignored path is left out"
		}
		line := itoa(n) + what
		if len(show) > 0 {
			line += ": " + stripBidi(strings.Join(show, ", "))
			if n > len(show) {
				line += ", …"
			}
		}
		v.After = append(v.After, line+".")
	}
	if len(c.Files) == 0 && c.Refused == "" {
		v.Before = append(v.Before, "The AI changed no files.")
		return
	}
	if !c.Sendable() {
		if c.Refused != "" {
			v.Before = append(v.Before, c.Refused)
		}
		v.After = append(v.After, "This change cannot be sent from here. Make the pull request by hand, or move the card to Ready to run it again.")
		return
	}
	round := 1
	if pr := st.c.Entry.PR; pr != nil {
		if round = max(pr.Round, 1); pr.branchBegun() {
			round++
		}
	}
	issue, base := "#"+itoa(st.c.Entry.Issue), st.c.Entry.Branch
	says := "Creates the branch " + repositoryPRBranch(st.c.Entry.Issue, st.c.Title, round) + " from issue " + issue + " and a pull request into " + base + "."
	if st.who != "" {
		says += " Reviewer: " + st.who + "."
	}
	if base == c.Default {
		says += " Merging it closes issue " + issue + "."
	} else {
		says += " Issue " + issue + " must be closed by hand, because " + base + " is not the default branch."
	}
	says += " GAOS then starts one paid AI review."
	v.After = append(v.After, says, "GAOS has checked the files for known secrets, but nobody has read them.")
	v.Seen = c.Digest
	st.act(v, "Open pull request")
}

// reviewTimes says when the AI review finished and how long it took, and when one that runs now started
// (D-160). A time that is not known is left out: EXITED alone does not tell an answer from a failure, so
// the state of AIProgress decides.
func (s *server) reviewTimes(ctx context.Context, productID string, o reviewOutcome) []string {
	var out []string
	if o.Read != nil {
		if p, err := s.store.AIProgress(ctx, productID, o.Read.ID); err == nil && p.State == aiAnswered && p.StartedAt > 0 && p.EndedAt >= p.StartedAt {
			out = append(out, "The AI review finished at "+pageTime(p.EndedAt)+". It took "+fmtDur(p.EndedAt-p.StartedAt)+" from sending to answer.")
		}
	}
	if o.Latest == nil || o.Current {
		return out
	}
	p, err := s.store.AIProgress(ctx, productID, o.Latest.ID)
	if err != nil || p.StartedAt <= 0 {
		return out
	}
	switch p.State {
	case aiContacting, aiPending, aiProcessing:
		which := "The AI review"
		if o.Posted {
			which = "A new AI review"
		}
		out = append(out, which+" started at "+pageTime(p.StartedAt)+".")
	}
	return out
}

// result builds the section now. again reads the files anew even when a failure is fresh.
func (s *server) result(r *http.Request, c repositoryCard, again bool) *ResultView {
	d := s.repositoryPRs
	ss, _ := sessionOf(r)
	_, replay := s.mut(r).(readOnly)
	st := resultState{c: c, admin: requestAdmin(r) && !ss.ReadOnly && !replay, now: time.Now().Unix(), setUp: d.reviewer != "", who: d.reviewer}
	v := newResultView(c.Batch.Product, c.Entry.Card)
	v.Shown = c.Review || c.Entry.PR != nil
	var facts pullFacts
	if pr := c.Entry.PR; pr != nil && pr.Number > 0 {
		facts, _ = d.pulls.read(r.Context(), d.gh, c, false)
		if facts.State != "" && (facts.State != "open" || (mergeWhy(c, facts) == "") != (pr.OK != "")) {
			d.dueNow(c.Entry.Card) // the sheet writes nothing; the watch looks soon
		}
		desk := s.newReviewDeskAt(r.Context(), st.admin, replay)
		st.review = desk.review(c.Batch.Product, c.Entry.Repository, pr.Number)
		owner, name := splitRepo(c.Entry.Repository)
		row, _ := desk.row(c.Batch.Product, owner, name, pr.Number)
		st.waits = row.CapSkippedAt > 0
		if !pr.busy(st.now) && (facts.State != FixPRClosed || pr.Merged != nil) {
			st.times = s.reviewTimes(r.Context(), c.Batch.Product, st.review)
		}
	}
	if !st.recorded(v, facts) {
		change, err := d.change(r.Context(), c, false, again)
		st.changed(v, change, err)
	}
	words := append(append([]string(nil), v.Before...), v.PullSays)
	if v.Pull > 0 {
		words[len(words)-1] = "Pull request #" + itoa(v.Pull) + " " + v.PullSays
	}
	if len(v.Files) > 0 && !v.Poll {
		words = append(words, itoa(len(v.Files))+" changed file"+pluralS(len(v.Files))+".")
	}
	say := strings.TrimSpace(strings.Join(append(append(words, v.After...), v.Last...), " "))
	was := shortHash(say, 8)
	if r.URL.Query().Get("was") != was {
		v.Say = say
	}
	v.URL += was
	return v
}

func (s *server) repositoryResultCard(w http.ResponseWriter, r *http.Request) (repositoryCard, bool) {
	if s.repositoryPRs == nil {
		s.failStatus(w, r, reject("Repository tasks are not enabled."), http.StatusServiceUnavailable)
		return repositoryCard{}, false
	}
	c, ok := s.repositoryPRs.store.repositoryCard(r.PathValue("id"), r.PathValue("taskId"))
	if !ok {
		s.failStatus(w, r, reject("Repository task not found."), http.StatusNotFound)
	}
	return c, ok
}

// handleRepositoryResult is GET /ui/repository-result/{id}/{taskId}.
func (s *server) handleRepositoryResult(w http.ResponseWriter, r *http.Request) {
	if !s.requireBO(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	c, ok := s.repositoryResultCard(w, r)
	if !ok {
		return
	}
	s.renderResult(w, r, c, r.URL.Query().Get("again") == "1")
}

func (s *server) renderResult(w http.ResponseWriter, r *http.Request, c repositoryCard, again bool) {
	v := s.result(r, c, again)
	v.OOB = true
	s.rend.Render(w, http.StatusOK, "timing-result-answer", v)
}

// handleRepositoryPR is POST /products/{id}/board/cards/{taskId}/pull-request, with the digest of the
// files the operator was shown in the form field seen. It answers once the click is stored.
func (s *server) handleRepositoryPR(w http.ResponseWriter, r *http.Request) {
	s.repositoryClick(w, r, "open a pull request", func(c repositoryCard, actor string) error {
		return s.repositoryPRs.claim(r.Context(), c, r.PostFormValue("seen"), actor)
	})
}

// handleRepositoryMerge is POST /products/{id}/board/cards/{taskId}/merge, with the commit the operator was
// shown in the form field head (D-156, BR-82).
func (s *server) handleRepositoryMerge(w http.ResponseWriter, r *http.Request) {
	s.repositoryClick(w, r, "merge a pull request", func(c repositoryCard, actor string) error {
		return s.repositoryPRs.claimMerge(r.Context(), c, r.PostFormValue("head"), actor)
	})
}

// repositoryClick checks who clicks and what for, stores the click and shows where it is.
func (s *server) repositoryClick(w http.ResponseWriter, r *http.Request, what string, claim func(repositoryCard, string) error) {
	ss, ok := sessionOf(r)
	switch {
	case !ok || ss.Email == "":
		s.failStatus(w, r, reject("Sign in to the back office."), http.StatusUnauthorized)
		return
	case ss.ReadOnly:
		s.failStatus(w, r, reject(msgReadOnly), http.StatusForbidden)
		return
	case !autoFixAdmin(ss.Email):
		s.failStatus(w, r, reject("Only accounts on the auto-fix admin list can "+what+"."), http.StatusForbidden)
		return
	}
	if _, replay := s.mut(r).(readOnly); replay {
		s.failStatus(w, r, reject("This view is a replay; nothing is written."), http.StatusConflict)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		s.failStatus(w, r, reject("The form could not be read."), http.StatusBadRequest)
		return
	}
	c, ok := s.repositoryResultCard(w, r)
	if !ok {
		return
	}
	err := claim(c, actorAlias(ss.Email))
	switch {
	case errors.Is(err, errRepoPRBusy), err == nil: // another click won, or this one: show where it is
	case errors.Is(err, ErrRejected):
		s.failStatus(w, r, err, http.StatusConflict)
		return
	default:
		s.failStatus(w, r, reject("The click could not be stored, so nothing was sent. Try again."), http.StatusServiceUnavailable)
		return
	}
	if c, ok = s.repositoryPRs.store.repositoryCard(c.Batch.Product, c.Entry.Card); ok {
		s.renderResult(w, r, c, false)
	}
}
