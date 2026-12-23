package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Creating the draft pull request (D-091, design §8.3). GAOS does it, in the
// dashboard process: the write token never enters a workspace or a packet. The
// agent's reply is persisted on the FixPR record before the first write, every
// step is idempotent and keyed by the branch, and GAOS never marks a pull
// request ready, merges, force-updates or pushes to a default branch. It closes
// only the gaos/fix- draft a retarget replaced (D-108, closeSuperseded).

// The labels every auto-fix pull request carries.
var fixPRLabels = []string{LabelAIAssisted, "defect-auto-fix"}

// fixLabelsOf are the labels of one fix: a unit defect's also names its worker, on GitHub (D-158).
func fixLabelsOf(d Defect, owner, repo string) []string {
	if d.Kind == DefectKindUnit && forgeOf(owner, repo) == forgeGitHub {
		return append(fixPRLabels[:len(fixPRLabels):len(fixPRLabels)], LabelAIUnitTestWorker)
	}
	return fixPRLabels
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// fixBranch is gaos/fix-<slug>: the lower-cased defect or case id, at most 60
// characters, with -<gen> appended for a later generation.
func fixBranch(d Defect) string {
	slug := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(d.Ref()), "-"), "-")
	if d.Kind == DefectKindUnit {
		// unit-<h8>-<repo/base slug> (D-105 §7.5): two unit defects never share a branch.
		slug = "unit-" + unitH8(d) + "-" + strings.Trim(slugRe.ReplaceAllString(strings.ToLower(d.Repo+"/"+d.UnitBase), "-"), "-")
	}
	if len(slug) > 60 {
		slug = strings.Trim(slug[:60], "-")
	}
	if slug == "" {
		slug = "defect"
	}
	if d.Gen > 1 {
		slug += "-" + strconv.Itoa(d.Gen)
	}
	return fixRefPrefix + slug
}

// fixPRID is the record's id.
func fixPRID(d Defect) string {
	return "fx-" + sanitizeIDPart(d.Key) + "-" + strconv.Itoa(max(d.Gen, 1))
}

// fixCommitSubject is `fix(<first path segment>): <summary> (<defect id>)`.
func fixCommitSubject(plan fixPlan, summary, ref string) string {
	seg := strings.SplitN(plan.Files[0].Path, "/", 2)[0]
	if !strings.Contains(plan.Files[0].Path, "/") {
		seg = strings.TrimSuffix(seg, path.Ext(seg))
	}
	return fmt.Sprintf("fix(%s): %s (%s)", seg, prSummaryLine(summary), prInlineText(ref, 40))
}

// fixCommitMessage carries the trailers adoption looks for.
func fixCommitMessage(subject, key string) string {
	return subject + "\n\n" + fixTrailer(key) + "\nAI-Assisted: true\n"
}

func fixTrailer(key string) string { return "GAOS-Defect: " + key }

func hasTrailer(message, key string) bool {
	for _, l := range strings.Split(message, "\n") {
		if strings.TrimSpace(l) == fixTrailer(key) {
			return true
		}
	}
	return false
}

// fixEligible is §5.3's record-based rule. The answer is "" when a pull request
// may be opened, else why not. It looks at the record and the product's
// configuration, never at a label, whoever dispatched the card.
func fixEligible(d Defect, taskID string, gen int, af AutoFix, tokens forgeTokens, uc UnitChecks, effectiveBase string) string {
	unit := d.Kind == DefectKindUnit
	switch {
	case d.FixTask != taskID:
		return "the record names another fix card"
	case d.Difficulty != "easy":
		return "the verdict is not easy"
	case d.AutomationType != "be":
		return "the defect is not a backend defect"
	case d.Regression && !unit: // an admin released a reopened unit defect (D-091 (8) amended)
		return "the defect is a regression"
	case d.Gen != gen:
		return "the card is of an older generation"
	case d.State != DefectStateTriaged:
		return "the defect is " + d.State
	case d.BaseOverride != "" && !containsFold(af.AllowedBases, d.BaseOverride):
		return "the retarget base is no longer allowed"
	case unit && (d.UnitBase == "" || (d.UnitBase != effectiveBase && !unitIsExtraBase(uc, d.UnitBase))):
		return "the unit-test base is no longer allowed"
	case !af.Enabled:
		return whyAutoFixOff
	case autoFixPreconditions(af, tokens) != nil:
		return "the auto-fix preconditions do not hold"
	}
	for _, r := range d.TargetRepos {
		if strings.EqualFold(r, d.Repo) {
			return ""
		}
	}
	return "the repository is not a kept target"
}

// defectFixer is the after-run hook of a fixer card and the boot job.
type defectFixer struct {
	st Store
	// gh is the GitHub write client the revision write uses (D-112, GitHub only);
	// nil: the write token is not configured.
	gh *ghWriter
	// fw and rd are the fix path's write and read surfaces (D-113, D-115): the
	// per-repo router in production; nil falls back to an adapter over gh.
	fw forgeWriter
	rd forgeReader
	// review posts the "draft fix" line on a reviewed pull request with the
	// review token (D-102 §6.4); nil: no line.
	review interface {
		postComment(ctx context.Context, owner, repo string, number int, body string) error
	}
	tokens forgeTokens
	notify func(ctx context.Context, t TaskRecord, kind, text string)
	logf   func(string, ...any)

	mu   sync.Mutex
	busy map[string]bool
}

// writer is the fix path's write surface: fw, else the GitHub writer; nil when neither is set.
func (p *defectFixer) writer() forgeWriter {
	switch {
	case p.fw != nil:
		return p.fw
	case p.gh != nil:
		return p.gh
	}
	return nil
}

// reader is the fix path's read surface (the review fix's fresh reads): rd, else
// the GitHub writer's reads; nil when neither is set.
func (p *defectFixer) reader() forgeReader {
	switch {
	case p.rd != nil:
		return p.rd
	case p.gh != nil:
		return &forges{ghw: p.gh}
	}
	return nil
}

func (p *defectFixer) claim(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy == nil {
		p.busy = map[string]bool{}
	}
	if p.busy[key] {
		return false
	}
	p.busy[key] = true
	return true
}

func (p *defectFixer) release(key string) {
	p.mu.Lock()
	delete(p.busy, key)
	p.mu.Unlock()
}

// afterRun reads a finished fixer's reply. A card that is not eligible ends in
// Review with its reply (the edits) stored as the run's artifact: no pull
// request, whatever the card was labelled.
func (p *defectFixer) afterRun(ctx context.Context, t TaskRecord, reply string) {
	if t.Role != "fixer" || t.Status != StatusReview {
		return
	}
	key, gen, job, ok := parseDefectCardKey(t.DedupKey)
	if !ok || job != defectJobFix {
		return
	}
	if !p.claim(key) {
		return
	}
	defer p.release(key)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	d, err := p.st.DefectByKey(ctx, t.DeskID, key)
	if err != nil {
		return
	}
	af, err := p.st.AutoFixOf(ctx, t.DeskID)
	if err != nil {
		return
	}
	uc, eff := p.unitBases(ctx, d, af)
	if why := fixEligible(d, t.ID, gen, af, p.tokens, uc, eff); why != "" || !forgeHasWrite(p.writer(), d.Repo) {
		if why == whyAutoFixOff { // D-151: final, or the next boot would offer the reply again
			p.endOff(ctx, t, FixPR{}, d)
			return
		}
		p.logf("autofix: %s ends in review without a pull request", t.ID)
		return
	}
	fr, err := parseFix(reply)
	if err != nil {
		code := "fix-missing"
		var fe *fixError
		if errors.As(err, &fe) {
			code = fe.Code
		}
		p.logf("autofix: unreadable fix reply: %s", code)
		if isRevision(d) { // the round ends, so the next review can plan another (D-112)
			_, _ = p.st.CloseReviewDefect(ctx, d.ProductID, d.Key, BlockUnreadable)
		}
		_, _ = p.st.ResolvePRCard(ctx, t.DeskID, t.ID, StatusBlocked, BlockUnreadable)
		return
	}
	p.run(ctx, t, d, af, fr, FixPR{})
}

// refuseReview is a review fix's refusal (D-102 §6.4): the defect is closed
// with the refusal as its rule, then the card is blocked with it as its reason.
func (p *defectFixer) refuseReview(ctx context.Context, t TaskRecord, rec FixPR, d Defect, why string) {
	_, _ = p.st.CloseReviewDefect(ctx, d.ProductID, d.Key, why)
	p.block(ctx, t, rec, why, "review fix refused")
}

// block ends the card BLOCKED with a reason and closes the record, if any.
func (p *defectFixer) block(ctx context.Context, t TaskRecord, rec FixPR, reason, detail string) {
	p.logf("autofix: %s blocked %s (%s)", t.ID, reason, detail)
	_, _ = p.st.ResolvePRCard(ctx, t.DeskID, t.ID, StatusBlocked, reason)
	p.closeRecord(ctx, rec)
}

func (p *defectFixer) closeRecord(ctx context.Context, rec FixPR) {
	if rec.ID != "" && rec.State == FixPRPreparing {
		rec.State, rec.UpdatedAt = FixPRClosed, autoFixNow()
		_, _ = p.st.UpsertFixPR(ctx, rec)
	}
}

// failed classifies an error: GAOS's own refusals block the card, anything else
// is GitHub refusing a write and fails it github-<class>.
func (p *defectFixer) failed(ctx context.Context, t TaskRecord, rec FixPR, err error) {
	var fb *fixBlock
	switch {
	case errors.As(err, &fb):
		p.block(ctx, t, rec, fb.Reason, fb.Detail)
	case errors.Is(err, errDraftUnsupported):
		p.block(ctx, t, rec, BlockDraftUnsupported, "draft")
	default:
		class := ghErrorClass(err)
		p.logf("autofix: %s failed github-%s", t.ID, class)
		_, _ = p.st.ResolvePRCard(ctx, t.DeskID, t.ID, StatusFailed, "github-"+class)
		p.closeRecord(ctx, rec)
	}
}

// run is §8.3. rec is the stored record of a resumed run, or the zero value.
func (p *defectFixer) run(ctx context.Context, t TaskRecord, d Defect, af AutoFix, fr FixReply, rec FixPR) {
	if isRevision(d) { // D-112 §4.4: a revision fast-forwards the pull request's own branch
		p.runRevision(ctx, t, d, af, fr, rec)
		return
	}
	owner, repo, ok := ghOwnerRepo(d.Repo)
	w := p.writer()
	if !ok || !forgeHasWrite(w, d.Repo) {
		p.block(ctx, t, rec, BlockUnreadable, "no repository")
		return
	}
	packet := map[string]DefectContextFile{}
	for _, f := range d.Context.Files {
		if strings.EqualFold(f.Repo, d.Repo) {
			packet[f.Path] = f
		}
	}
	baseName := af.BaseBranch
	if d.BaseOverride != "" { // a retarget's fix opens against the new base (design §6.4)
		baseName = d.BaseOverride
	}
	review := d.Kind == DefectKindReview
	if review { // a review fix goes into the reviewed pull request's own branch (D-102 §6.3)
		baseName = d.ReviewBranch
	}
	guard := fixGuard{}
	if d.Kind == DefectKindUnit { // against the branch whose tests failed (D-105 §7.5)
		baseName = d.UnitBase
		if unitIsBuild(d) {
			guard = fixGuard{Build: true, Summary: d.Excerpt}
		} else {
			guard = fixGuard{Unit: true, Protected: d.UnitFiles}
		}
	}
	base, head, err := w.head(ctx, owner, repo, baseName)
	if err != nil {
		p.failed(ctx, t, rec, err)
		return
	}
	if review && !strings.EqualFold(head, d.ReviewHead) {
		// The parent of the fix is exactly the reviewed commit, or there is no fix.
		p.refuseReview(ctx, t, rec, d, ReviewBaseMoved)
		return
	}
	plan, err := checkFix(fr, packet, af.forRepo(owner+"/"+repo), func(fp string) (ghTreeEntry, error) {
		return w.fileEntry(ctx, owner, repo, head, fp)
	}, guard)
	if err != nil {
		p.failed(ctx, t, rec, err)
		return
	}
	if review {
		if outside := reviewOutsidePaths(plan, d.Files); outside != "" {
			p.refuseReview(ctx, t, rec, d, ReviewOutsidePaths)
			return
		}
	}
	if screenBody(fr.Summary + "\n" + fr.Before + "\n" + fr.After) {
		p.block(ctx, t, rec, BlockEgress, "the pull-request text matched a secret detector")
		return
	}
	branch := fixBranch(d)
	ciKind, wfs, unreadable, err := w.ciFiles(ctx, owner, repo, head)
	if err != nil {
		p.failed(ctx, t, rec, err)
		return
	}
	if len(unreadable) > 0 {
		p.block(ctx, t, rec, BlockCISecrets, "a workflow could not be read")
		return
	}
	changed := make([]string, 0, len(plan.Files))
	for _, f := range plan.Files {
		changed = append(changed, f.Path)
	}
	// GitHub: a workflow that runs with secrets on the fix branch refuses the write. GitLab
	// (D-115): GAOS cannot read the variables; the operator's statement covers them, and a
	// change to one of the resolved CI files refuses the write.
	risk := ciSecretsRisk
	if ciKind == ciFileKindGitLab {
		risk = func(files map[string]string, _, _ string, changed []string) (string, bool) {
			return glCIChanged(files, changed)
		}
	}
	if wf, risky := risk(wfs, branch, base, changed); risky {
		p.block(ctx, t, rec, BlockCISecrets, wf)
		return
	}

	// The parsed reply is stored before the first write, so a restart never pays
	// for a second agent turn.
	now := autoFixNow()
	if rec.ID == "" {
		stored, _ := json.Marshal(fr)
		rec = FixPR{ID: fixPRID(d), ProductID: d.ProductID, DefectKey: d.Key, Repo: d.Repo, State: FixPRPreparing,
			CreatedAt: now, TaskID: t.ID, Difficulty: d.Difficulty, Branch: branch, BaseSHA: head, Base: baseIfValid(base),
			RetargetedFrom: retargetedFromOf(d),
			Before:         capBytes(stripBR53(fr.Before), 1<<10), After: capBytes(stripBR53(fr.After), 1<<10), Reply: string(stored)}
	}
	rec.UpdatedAt = now
	if _, err := p.st.UpsertFixPR(durably(ctx), rec); err != nil {
		p.logf("autofix: the record could not be stored: %v", err)
		return
	}

	subject := fixCommitSubject(plan, fr.Summary, d.Ref())
	in := prBodyIn{Defect: d.Ref(), Title: d.Title, Summary: fr.Summary, Before: fr.Before, After: fr.After,
		Limits: fmt.Sprintf("%d file(s); %d changed line(s) outside tests (cap %d), %d in tests (cap %d).",
			len(plan.Files), plan.NonTest, fixMaxNonTest, plan.TestLines, fixMaxTest)}
	for _, f := range plan.Files {
		in.Files = append(in.Files, f.Path)
		if f.Add && d.Kind == DefectKindUnit {
			in.Added = append(in.Added, f.Path)
		}
	}

	created := false
	if rec.Number == 0 && review {
		// Check point 2 (D-102 §6.4): fresh reads with the write token's client,
		// before any branch exists, so a refusal leaves nothing behind.
		m, _ := configuredProduct(ctx, p.st, d.ProductID)
		why, err := checkReviewFix(ctx, p.reader(), d, m)
		if err != nil {
			p.failed(ctx, t, rec, err)
			return
		}
		if why != "" {
			p.refuseReview(ctx, t, rec, d, why)
			return
		}
	}
	if rec.Number == 0 {
		files := make([]FileChange, 0, len(plan.Files))
		for _, f := range plan.Files {
			files = append(files, FileChange{Path: f.Path, Content: f.New, Mode: f.Mode})
		}
		if p.switchedOff(ctx, d.ProductID) {
			p.endOff(ctx, t, rec, d)
			return
		}
		var commit string
		commit, created, err = w.commitFiles(ctx, owner, repo, FileWrite{Kind: writeKindFix, Branch: branch,
			ParentSHA: head, Message: fixCommitMessage(subject, d.Key), Trailer: d.Key, Files: files,
			Dir: automationDir(af, owner+"/"+repo)})
		if err != nil {
			p.failed(ctx, t, rec, err)
			return
		}
		rec.CommitSHA = commit
		num, url, found, err := w.findPR(ctx, owner, repo, branch)
		if err == nil && !found && p.switchedOff(ctx, d.ProductID) {
			if created {
				if derr := w.deleteRef(ctx, owner, repo, branch); derr != nil {
					p.logf("autofix: the branch of %s could not be deleted", t.ID)
				}
			}
			p.endOff(ctx, t, rec, d)
			return
		}
		if err == nil && !found {
			num, url, err = w.createPR(ctx, owner, repo, subject, branch, base, renderPRBody(af.PRTemplate, in))
		}
		if err != nil {
			if created {
				if derr := w.deleteRef(ctx, owner, repo, branch); derr != nil {
					p.logf("autofix: the branch of %s could not be deleted", t.ID)
				}
			}
			p.failed(ctx, t, rec, err)
			return
		}
		rec.Number, rec.URL = num, url
		rec.UpdatedAt = autoFixNow()
		_, _ = p.st.UpsertFixPR(ctx, rec)
		// The pull request exists: a label or comment that fails is logged, and
		// the branch is kept (deleting it would close the pull request).
		if err := w.addComment(ctx, owner, repo, num, prCommentBody(in)); err != nil {
			p.logf("autofix: the comment of %s#%d could not be posted: %s", rec.Repo, num, ghErrorClass(err))
		}
		if review && p.review != nil {
			if err := p.review.postComment(ctx, owner, repo, reviewNumber(d), "GAOS opened a draft fix: "+url); err != nil {
				p.logf("autofix: the draft-fix line could not be posted: %s", ghErrorClass(err))
			}
		}
		p.linkRetarget(ctx, owner, repo, d, rec)
	}
	if err := w.addLabels(ctx, owner, repo, rec.Number, fixLabelsOf(d, owner, repo)); err != nil {
		p.logf("autofix: the labels of %s#%d could not be set: %s", rec.Repo, rec.Number, ghErrorClass(err))
	}
	if _, err := p.st.OpenFixPR(ctx, d.ProductID, t.ID, rec); err != nil {
		p.logf("autofix: the opened pull request could not be recorded: %v", err)
		return
	}
	p.closeSuperseded(ctx, d.ProductID, rec)
	if p.notify != nil {
		tag := ""
		if rec.RetargetedFrom != "" {
			tag = " (retarget)"
		}
		p.notify(ctx, t, "fix:pr", d.ProductID+" · auto-fix draft PR"+tag+" "+d.Ref()+": "+rec.URL)
		rec.State, rec.WaSent, rec.UpdatedAt = FixPRDraft, true, autoFixNow()
		_, _ = p.st.UpsertFixPR(ctx, rec)
	}
}

// resumeFixPRs is the boot job (§8.3): every `preparing` record runs again from
// its stored reply, and a fixer card in review with no record is read again from
// its stored reply artifact.
func (p *defectFixer) resumeFixPRs(ctx context.Context) {
	f, err := p.st.Snapshot(ctx)
	if err != nil || f.Stats.Replay || p.writer() == nil {
		return
	}
	for _, desk := range f.Desks {
		pid := desk.ID
		recs, _ := p.st.FixPRs(ctx, pid)
		have := map[string]bool{}
		for _, r := range recs {
			have[r.TaskID] = true
			if r.State != FixPRPreparing {
				continue
			}
			p.resumeOne(ctx, pid, r)
		}
		cards, _ := p.st.PRCards(ctx, pid)
		for _, c := range cards {
			if c.Role != "fixer" || c.Status != StatusReview || have[c.ID] {
				continue
			}
			conv, err := p.st.Conversation(ctx, pid, c.ID)
			if err != nil || len(conv.Attempts) == 0 {
				continue
			}
			p.afterRun(ctx, c, conv.Attempts[len(conv.Attempts)-1].Reply)
		}
		// D-108 §4.4: a replaced record a crash or a failed close left open is closed now.
		recs, _ = p.st.FixPRs(ctx, pid)
		byID := map[string]FixPR{}
		for _, r := range recs {
			byID[r.ID] = r
		}
		for _, o := range recs {
			if n, ok := byID[o.RetargetedTo]; ok && fixOpen(o.State) && o.RetargetedTo != "" && (fixOpen(n.State) || n.State == FixPRMerged) {
				p.closeSuperseded(ctx, pid, n)
			}
		}
	}
}

// closeSuperseded closes, on GitHub, the pull request a retarget's new one replaced (D-108,
// design §4.2). rec is the new record, already stored. GitHub is read first: a pull request
// already closed or merged is recorded as it is. Best effort: a failure is logged, the record
// stays open, the page lists it as superseded and the next boot's sweep tries again.
func (p *defectFixer) closeSuperseded(ctx context.Context, productID string, rec FixPR) {
	if rec.RetargetedFrom == "" || !forgeHasWrite(p.writer(), rec.Repo) {
		return
	}
	w := p.writer()
	recs, err := p.st.FixPRs(ctx, productID)
	if err != nil {
		return
	}
	m, err := p.st.Master(ctx, productID)
	if err != nil {
		return
	}
	var old FixPR
	for _, r := range recs {
		if r.ID == rec.RetargetedFrom {
			old = r
		}
	}
	if old.ID == "" || !fixOpen(old.State) || !closableFix(m, old) {
		return
	}
	oo, or, _ := ghOwnerRepo(old.Repo)
	sentence := func(tail string) string {
		return fmt.Sprintf("Superseded by %s#%d (base %s). %s", rec.Repo, rec.Number, baseOrUnknown(rec.Base), tail)
	}
	comment := func(body string) {
		if err := w.addComment(ctx, oo, or, old.Number, body); err != nil {
			p.logf("autofix: the superseded comment of %s#%d could not be posted: %s", old.Repo, old.Number, ghErrorClass(err))
		}
	}
	state, err := w.prState(ctx, oo, or, old.Number)
	if err == nil && state != "open" {
		_, _ = p.st.AdvanceFixPR(ctx, productID, FixPR{ID: old.ID, State: state, UpdatedAt: autoFixNow()})
		return
	}
	if err == nil {
		err = w.closePR(ctx, oo, or, old.Number)
	}
	if err != nil {
		p.logf("autofix: the superseded pull request %s#%d could not be closed: %s", old.Repo, old.Number, ghErrorClass(err))
		comment(sentence("This pull request is left open for a person to close."))
		return
	}
	comment(sentence("GAOS closed this pull request; its branch is kept."))
	if _, err := p.st.CloseFixPR(ctx, productID, old.ID, RuleRetarget, ""); err != nil {
		p.logf("autofix: the close of %s#%d could not be recorded: %v", old.Repo, old.Number, err)
	}
}

func (p *defectFixer) resumeOne(ctx context.Context, pid string, r FixPR) {
	if !p.claim(r.DefectKey) {
		return
	}
	defer p.release(r.DefectKey)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cards, _ := p.st.PRCards(ctx, pid)
	var card *TaskRecord
	for i := range cards {
		if cards[i].ID == r.TaskID {
			card = &cards[i]
		}
	}
	d, err := p.st.DefectByKey(ctx, pid, r.DefectKey)
	af, err2 := p.st.AutoFixOf(ctx, pid)
	var fr FixReply
	if card == nil || err != nil || err2 != nil || json.Unmarshal([]byte(r.Reply), &fr) != nil || card.Status != StatusReview {
		p.closeRecord(ctx, r)
		return
	}
	_, gen, _, _ := parseDefectCardKey(card.DedupKey)
	uc, eff := p.unitBases(ctx, d, af)
	if why := fixEligible(d, card.ID, gen, af, p.tokens, uc, eff); why != "" {
		if why == whyAutoFixOff {
			p.endOff(ctx, *card, r, d)
			return
		}
		p.logf("autofix: a stored fix of %s is no longer eligible", card.ID)
		p.closeRecord(ctx, r)
		return
	}
	p.run(ctx, *card, d, af, fr, r)
}

// baseIfValid keeps a base branch name only if it looks like one: a name read from GitHub is
// stored, shown and put in a comment, so it is checked first (design §6.4).
func baseIfValid(b string) string {
	if prRefOK(b) {
		return b
	}
	return ""
}

// retargetedFromOf is the record a retarget's fix replaces: the defect's current pull request while
// the override is set (OpenFixPR changes Defect.FixPR only when the new one opens).
func retargetedFromOf(d Defect) string {
	if d.BaseOverride != "" {
		return d.FixPR
	}
	return ""
}

// linkRetarget posts the comment that links a retarget's pull request to the one it replaced; the
// replaced one is commented on by closeSuperseded once its close is known (D-108).
// Fixed sentences, validated branch names and numbers only; best effort, never blocking (design §6.4).
func (p *defectFixer) linkRetarget(ctx context.Context, owner, repo string, d Defect, rec FixPR) {
	if rec.RetargetedFrom == "" {
		return
	}
	recs, err := p.st.FixPRs(ctx, d.ProductID)
	if err != nil {
		return
	}
	for _, old := range recs {
		if old.ID != rec.RetargetedFrom || old.Number <= 0 {
			continue
		}
		if _, _, ok := ghOwnerRepo(old.Repo); !ok {
			return
		}
		if err := p.writer().addComment(ctx, owner, repo, rec.Number, fmt.Sprintf("Retargeted from %s#%d (base %s).", old.Repo, old.Number, baseOrUnknown(old.Base))); err != nil {
			p.logf("autofix: the retarget comment of %s#%d could not be posted: %s", rec.Repo, rec.Number, ghErrorClass(err))
		}
		return // the old pull request's comment follows its close (closeSuperseded, D-108)
	}
}

func baseOrUnknown(b string) string {
	if prRefOK(b) {
		return b
	}
	return "unknown"
}

// unitBases is what fixEligible needs of a unit defect (D-105 §7.5): the product's
// unit checks and the effective base, read only for a unit defect. An unreadable
// default branch answers "", which refuses a unit defect on the default branch.
func (p *defectFixer) unitBases(ctx context.Context, d Defect, af AutoFix) (UnitChecks, string) {
	if d.Kind != DefectKindUnit {
		return UnitChecks{}, ""
	}
	m, err := p.st.Master(ctx, d.ProductID)
	if err != nil {
		return UnitChecks{}, ""
	}
	eff := af.BaseBranch
	if w := p.writer(); eff == "" && forgeHasWrite(w, d.Repo) {
		if owner, repo, ok := ghOwnerRepo(d.Repo); ok {
			if def, err := w.repoDefault(ctx, owner, repo); err == nil {
				eff = def
			}
		}
	}
	return m.UnitChecks, eff
}
