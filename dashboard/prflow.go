package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The pull-request flow (D-088, docs/designs/gaos-pr-agent-flows.md §6).
//
// A pull-request event arrives from Brain Town's reader, and GAOS plans the
// cards the work needs:
//
//	pr.opened          -> a PR review card and an e2e automation card
//	pr.merged          -> a unit test card
//	staging.deployed   -> an e2e run card (the staging callback, §8.2)
//
// The cards live on the product's PR workflow, never on the desk's own, so a
// pull request cannot reset the product's plan, progress or score.
//
// Three rules matter:
//
//   - The repository GAOS acts on is the PRODUCT's. The event says which
//     repository it saw; the product says which repositories it owns.
//   - A card carries its de-duplication key. A pull request that arrives twice
//     (the reader reconnects and replays) finds the card already there and
//     plans nothing. The store IS the record, so a restart forgets nothing.
//   - A draft, a fork and a burst are refused before they cost a model turn.

// skippedAutomationRepo is Result.Skipped when an automation repository's merge planned no
// unit-test card (D-121).
const skippedAutomationRepo = "automation-repo"

// ErrPRSkipped says an event was understood and deliberately not acted on. The
// message names the class and nothing the author controls.
var ErrPRSkipped = errors.New("pull request skipped")

// prWorkflowID is the product's PR workflow.
func prWorkflowID(productID string) string { return "wf-pr-" + productID }

// The jobs a card can be, and the key suffix each one carries.
const (
	prJobReviewer = "pr-reviewer"
	// prJobReviewerMerged is a review planned at merge for a merge request that was
	// a QA merge request at open and is not one at merge (D-116): comments only.
	prJobReviewerMerged = "pr-reviewer-merged"
	prJobE2EBuild       = "e2e-automation"
	prJobE2ERun         = "e2e-run"
	prJobUnitTest       = "unit-test"
	prTypeOpened        = "pr.opened"
	prTypeMerged        = "pr.merged"
	prTypeStaging       = "staging.deployed"
	prDefaultMaxOpn     = 5
)

// prMaxOpen is the number of open PR cards a product may hold (GAOS_PR_MAX_OPEN,
// default 5). A burst of pull requests is refused past it, so it cannot starve
// the product's own work.
func prMaxOpen() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GAOS_PR_MAX_OPEN"))); err == nil && n > 0 {
		return n
	}
	return prDefaultMaxOpn
}

// prAllowForks reports whether a pull request from a fork may open cards
// (GAOS_PR_ALLOW_FORKS=1). Off by default: a stranger's pull request would
// otherwise spend a model turn.
func prAllowForks() bool { return strings.TrimSpace(os.Getenv("GAOS_PR_ALLOW_FORKS")) == "1" }

// prCardSpec is one card of the routing table.
type prCardSpec struct {
	Job    string
	Role   string
	Labels []string
	Title  string
}

// reviewerRoleFor is the role of an opened pull request's reviewer card: the classified role when the
// flow set one (D-135), the legacy reviewer otherwise.
func reviewerRoleFor(ev PREvent) string {
	if isClassifiedReviewerRole(ev.ReviewerRole) {
		return ev.ReviewerRole
	}
	return roleReviewerLegacy
}

// prCardsFor is the routing table (§6.1). Every card is an implement task: a
// "review" task in GAOS is the reviewer of a written design, which a pull
// request is not.
func prCardsFor(ev PREvent) []prCardSpec {
	ref := ev.Repo + "#" + strconv.Itoa(ev.PRNumber)
	switch ev.Type {
	case prTypeOpened:
		return []prCardSpec{
			{Job: prJobReviewer, Role: reviewerRoleFor(ev), Labels: []string{LabelPRReviewAuto}, Title: "Review " + ref},
			{Job: prJobE2EBuild, Role: "qa", Labels: []string{LabelE2EAutomation}, Title: "E2E automation for " + ref},
		}
	case prTypeMerged:
		return []prCardSpec{
			{Job: prJobUnitTest, Role: "unit-test", Labels: []string{LabelUnitTest}, Title: "Unit tests for " + ref},
		}
	case prTypeStaging:
		return []prCardSpec{
			{Job: prJobE2ERun, Role: "qa", Labels: []string{LabelE2ERun},
				Title: "E2E run on staging " + ev.Repo + "@" + shortSHA(ev.Commit)},
		}
	}
	return nil
}

// idSHA is the part of a commit a card id carries: 12 characters, so two
// commits of one repository sharing a prefix is a 1-in-2^48 event, and the
// planner still checks the key rather than trusting the id (see freeCardID).
func idSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// prTitle is a card title made safe: it is capped, stripped of control
// characters and screened before it reaches a card, because the outbound Brain
// Town feed republishes titles. A title that fails the screen is replaced by
// the card's id (§7.1).
func prTitle(title, id string) string { return btTitle(true, id, title) }

// sanitizeIDPart keeps the letters, digits and dashes of a name, and turns
// everything else into a dash.
func sanitizeIDPart(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			sb.WriteRune(r)
		default:
			sb.WriteRune('-')
		}
	}
	out := strings.Trim(sb.String(), "-")
	if out == "" {
		out = "x"
	}
	return out
}

// prCardID is a card's id: readable, and unique per key.
func prCardID(workflow string, ev PREvent, job string) string {
	if ev.PRNumber == 0 {
		return workflow + "-" + sanitizeIDPart(ev.Org+"-"+ev.Repo) + "-" + sanitizeIDPart(idSHA(ev.Commit)) + "-" + job
	}
	return workflow + "-" + sanitizeIDPart(ev.Org+"-"+ev.Repo) + "-" + strconv.Itoa(ev.PRNumber) + "-" + job
}

// freeCardID answers an id no card holds. The key is the identity, not the id:
// an id already held by a card with another key (a commit prefix collision) gets
// a numeric suffix, so the new event plans its own card instead of being read
// as a replay of the other.
func (s *MemStore) freeCardID(id string) string {
	if s.taskByIDLocked(id) == nil {
		return id
	}
	for n := 2; ; n++ {
		cand := id + "-" + strconv.Itoa(n)
		if s.taskByIDLocked(cand) == nil {
			return cand
		}
	}
}

// taskByDedupKeyLocked finds the card that already carries a key.
func (s *MemStore) taskByDedupKeyLocked(key string) *TaskRecord {
	for i := range s.tasks {
		if s.tasks[i].DedupKey == key {
			return &s.tasks[i]
		}
	}
	return nil
}

// openPRCardsLocked counts a product's PR cards that are not finished.
func (s *MemStore) openPRCardsLocked(productID string) int {
	n := 0
	for i := range s.tasks {
		t := &s.tasks[i]
		// Defect cards have their own caps (D-091 §5.3); so do the API's cards and the
		// bundles' test planners (D-099, D-100): neither may make Brain Town skip.
		if t.DeskID != productID || t.DedupKey == "" || strings.HasPrefix(t.DedupKey, "defect:") ||
			t.APIOwner != "" || strings.HasPrefix(t.DedupKey, bundlePrefix) ||
			// Creates have their own cap and merged-spec runs none (D-103 §3.1, §4.2).
			strings.HasPrefix(t.DedupKey, stagingCreatePrefix) || strings.HasPrefix(t.DedupKey, qaMergedPrefix) ||
			// The automation planner has its own daily cap (D-111, v0.74.2).
			strings.HasPrefix(t.DedupKey, plannerKeyPrefix) {
			continue
		}
		switch t.Status {
		case StatusDone, StatusFailed, StatusCanceled:
		default:
			n++
		}
	}
	return n
}

// RulePRMerged names the actor of the move that cancels a card made moot.
const RulePRMerged = "pr-merged"

// PlanPullRequestCards plans the cards a pull-request event needs.
//
// It answers the ids of the cards it planned and of the ones already there;
// a replay plans nothing. A skipped event (a draft, the cap) answers
// ErrPRSkipped wrapped with its class. The events ride in the Result, like
// every other mutation's, so the caller commits them.
func (s *MemStore) PlanPullRequestCards(ctx context.Context, productID string, ev PREvent) (planned []string, existing []string, res Result, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.planPullRequestCardsLocked(productID, ev)
}

// planPullRequestCardsLocked is PlanPullRequestCards under the caller's lock (the
// staging planner calls it inside its own, D-103 §3.1).
func (s *MemStore) planPullRequestCardsLocked(productID string, ev PREvent) (planned []string, existing []string, res Result, err error) {
	m := s.masterPtr(productID)
	if m == nil {
		return nil, nil, Result{}, ErrNotFound
	}
	idx := s.deskIdxByID(productID)
	if idx < 0 {
		return nil, nil, Result{}, fmt.Errorf("no such product")
	}
	specs := withRepoKind(*m, ev, prCardsFor(ev))
	// A merge request that was a QA merge request at open and is not one at merge was
	// never reviewed: it gets a review at merge, comments only (D-116). Its job is not
	// a reviewer job, so the moot-cancel below leaves it alone.
	reviewOff := reviewOffFor(*m, ev.Org, ev.Repo) // D-165; a person's request goes through
	if s.isFixPRLocked(productID, ev.Org+"/"+ev.Repo, ev.PRNumber) {
		ev.Size = prSize{} // it has no row to hold a size, and limits of its own
	}
	// D-168: a huge pull request follows the same rules as a repository that is off.
	noAuto := reviewOff || ev.Size.huge()
	dropReview := noAuto && !ev.Asked
	if ev.Type == prTypeMerged && ev.QA == QANo && !ev.NoReview && !dropReview && s.taskByDedupKeyLocked(ev.Key(prJobReviewer)) == nil &&
		!s.hasReviewRowLocked(productID, ev.Org+"/"+ev.Repo, ev.PRNumber) {
		specs = append(specs, prCardSpec{Job: prJobReviewerMerged, Role: "pr-reviewer", Labels: []string{LabelPRReviewAuto},
			Title: "Review at merge " + ev.Repo + "#" + strconv.Itoa(ev.PRNumber)})
	}
	if len(specs) == 0 {
		return nil, nil, Result{}, nil
	}
	if !productOwns(m.Repos, ev.Org, ev.Repo) {
		return nil, nil, Result{}, fmt.Errorf("the product does not own %s/%s", ev.Org, ev.Repo)
	}
	if ev.Draft {
		return nil, nil, Result{}, fmt.Errorf("%w: draft", ErrPRSkipped)
	}
	d := s.desks[idx]
	wf := prWorkflowID(productID)

	// A fix-target repository of a product with unit checks on gets a watch instead of
	// the agent unit-test card, whatever the base (D-105 §4.2): that card ran nothing.
	unitDropped := ev.Type == prTypeMerged && m.UnitChecks.Enabled && unitFixTarget(*m, ev.Org+"/"+ev.Repo)
	// An automation repository holds the QA specs, not application code: its merge plans no
	// unit-test card, which no agent would run and which only filled the card cap (D-121). A
	// monorepo with an automation directory keeps it.
	automationMerge := ev.Type == prTypeMerged && automationRepo(*m, ev.Org+"/"+ev.Repo)
	// The unit-test creator is off unless an admin switched it on (D-151).
	creatorOff := ev.Type == prTypeMerged && !m.UnitTestAgent && !unitDropped && !automationMerge
	// The builder writes with the auto-fix token, so it needs auto-fix on and the repository as a target (D-169).
	noTarget := ev.Type == prTypeMerged && !unitDropped && !automationMerge && !creatorOff &&
		unitBuildOff(*m, ev.Org+"/"+ev.Repo) != ""
	// Which of the cards already exist.
	var fresh []prCardSpec
	reviewDropped := false
	for _, spec := range specs {
		if (unitDropped || automationMerge || creatorOff || noTarget) && spec.Job == prJobUnitTest {
			continue
		}
		if dropReview && spec.Job == prJobReviewer {
			reviewDropped = true
			continue
		}
		if t := s.taskByDedupKeyLocked(ev.Key(spec.Job)); t != nil {
			existing = append(existing, t.ID)
			continue
		}
		fresh = append(fresh, spec)
	}
	var events []Event

	// A merge of GAOS's own review fix into a feature branch is not a change of
	// its own (D-102 §3.4): that branch's merge is the one that gets a card.
	if ev.Type == prTypeMerged && s.ownReviewFixLocked(productID, ev) {
		return nil, nil, Result{Skipped: "own-fix"}, nil
	}
	// A merge makes a review or an e2e build that has not started moot, and
	// finishes a review that is waiting in REVIEW (design §3.1).
	if ev.Type == prTypeMerged {
		var moot []*TaskRecord
		for _, job := range []string{prJobReviewer, prJobE2EBuild} {
			if t := s.taskByDedupKeyLocked(ev.Key(job)); t != nil {
				moot = append(moot, t)
			}
		}
		moot = append(moot, s.reReviewCardsLocked(productID, ev)...) // D-112 §4.5
		for _, t := range moot {
			job := keyJob(t.DedupKey)
			if isReviewerJob(job) && t.Status == StatusReview {
				events = append(events, s.finishMergedReviewLocked(t)...)
				continue
			}
			if job == prJobE2EBuild && t.Status == StatusBlocked && ev.MergeChecked {
				events = append(events, s.cancelMergedE2ELocked(t)...) // D-120 §2.3
				continue
			}
			if t.Status != StatusPending && t.Status != StatusReady {
				continue
			}
			if mv, ok := s.moveTaskLocked(t.ID, StatusCanceled, RulePRMerged); ok {
				events = append(events, mv)
			}
		}
	}
	// ... and so does its review fix, if the fix has not started (D-102 §7).
	var closed []Defect
	if ev.Type == prTypeMerged && ev.MergeChecked {
		ds := s.revisionDefectsLocked(productID, ev.Org, ev.Repo, ev.PRNumber) // D-112 §4.5: and its revisions
		if d := s.defects[reviewDefectKey(productID, ev.Org, ev.Repo, ev.PRNumber)]; d != nil {
			ds = append(ds, d)
		}
		for _, d := range ds {
			if defectFinal(d.State) {
				continue
			}
			if t := s.taskByIDLocked(d.FixTask); t != nil && (t.Status == StatusPending || t.Status == StatusReady) {
				if mv, ok := s.moveTaskLocked(t.ID, StatusCanceled, RulePRMerged); ok {
					events = append(events, mv)
				}
				events = append(events, s.setDefectStateLocked(d, DefectStateClosed, RulePRMerged, ""))
				closed = append(closed, d.Clone())
			}
		}
	}
	// The Pull requests page's row (design §4.3): written after the ownership and draft checks and
	// before the early return, so a repeated event fills a missing row. A pull request refused by
	// the cap below has no card and so no row.
	rows := s.reviewRowLocked(m, ev)
	if ev.Type == prTypeMerged { // D-120 §2.2: a merged pull request no longer waits for room
		rows = withRows(rows, s.clearCapSkippedLocked(productID, ev.Org+"/"+ev.Repo, ev.PRNumber)...)
	}
	// The assignment gate (D-102 §3.4): on a configured product a role with no
	// assigned agent plans no card. It runs after the merge cancel and the row,
	// and it is not an error, so the row above is persisted with the result.
	fresh, skipped := gateUnassigned(*m, fresh)
	if unitDropped {
		skipped = joinSkipped(skipped, skippedUnitChecks)
	}
	if automationMerge {
		skipped = joinSkipped(skipped, skippedAutomationRepo)
	}
	if creatorOff {
		skipped = joinSkipped(skipped, skippedUnitCreator)
	}
	if noTarget {
		skipped = joinSkipped(skipped, skippedUnitTarget)
	}
	if reviewDropped {
		why := skippedRepoReview
		if ev.Size.huge() {
			why = skippedHuge
		}
		skipped = joinSkipped(skipped, why)
	}
	if len(fresh) == 0 && len(events) == 0 {
		if reviewDropped { // nothing is left to wait for room, and the oldest waiting one goes first
			rows = withRows(rows, s.clearCapSkippedLocked(productID, ev.Org+"/"+ev.Repo, ev.PRNumber)...)
		}
		return nil, existing, Result{PullRequests: rows, Skipped: skipped}, nil
	}
	// D-120 §2.0: the cap refuses an opened pull request or a staging run, never a merge's cards;
	// an opened one also waits behind the pull requests already waiting for room (no overtaking).
	capped := len(fresh) > 0 && ev.Type != prTypeMerged && s.openPRCardsLocked(productID) >= prMaxOpen()
	if len(fresh) > 0 && ev.Type == prTypeOpened && !capped && !(noAuto && ev.Asked) {
		capped = s.waitingAheadLocked(productID, ev)
	}
	if capped {
		// D-165: its turn could not tell a person's request from an ordinary event, so it does not wait.
		if noAuto && ev.Asked {
			return nil, existing, Result{}, fmt.Errorf("%w: cap", ErrPRSkipped)
		}
		// D-120: an opened pull request the cap refuses is remembered on its row, not dropped;
		// replanCapped plans it once cards finish.
		if ev.Type == prTypeOpened {
			rows = withRows(rows, s.markCapSkippedLocked(m, ev)...)
			c := m.Clone()
			return nil, existing, Result{Master: &c, NewEvents: events, PullRequests: rows, Capped: true, Floor: s.floor(),
				Toast: "the card cap is full; the pull request waits for room"}, nil
		}
		if len(events) == 0 {
			return nil, existing, Result{}, fmt.Errorf("%w: cap", ErrPRSkipped)
		}
		// The moves above are already applied to the projection: commit them,
		// or they would live in memory only (design §3.1). Nothing is planned.
		c := m.Clone()
		return nil, existing, Result{Master: &c, NewEvents: events, PullRequests: rows, Capped: true, Floor: s.floor(),
			Toast: "the cap refused the new card(s); the moot moves were kept"}, nil
	}

	// D-133 §5.3: with the switch off an agent's card is not created. After the card cap above, so
	// a pull request the cap refused keeps waiting (BR-74).
	items := make([]cardItem, 0, len(fresh))
	dropped := false
	for _, spec := range fresh {
		if !s.aiEnabled() && labelsAllowDispatch(spec.Labels) {
			what := aiPRMerged
			if ev.Type == prTypeOpened {
				what = aiPROpened
			}
			events = append(events, s.aiDropLocked(productID, what, aiPRRef(ev.Org+"/"+ev.Repo, ev.PRNumber), spec.Role)...)
			dropped = true
			continue
		}
		items = append(items, cardItem{Key: ev.Key(spec.Job), ID: prCardID(wf, ev, spec.Job), Title: spec.Title, Spec: spec,
			AutoDispatch: reviewerAutoStart(*m, spec.Role)})
	}
	var pevs []Event
	planned, _, pevs = s.planCardsLocked(m, d, items, fmt.Sprintf("%d task(s) planned from %s on %s", len(fresh), ev.Type, ev.Repo))
	events = append(events, pevs...)
	if len(planned) > 0 {
		switch ev.Type {
		case prTypeOpened:
			events = append(events, s.emit(PullRequestOpened, productID,
				"pull request opened: "+ev.Repo+"#"+strconv.Itoa(ev.PRNumber), KindKnow, deskPayload(d)))
		case prTypeMerged:
			events = append(events, s.emit(PullRequestMerged, productID,
				"pull request merged: "+ev.Repo+"#"+strconv.Itoa(ev.PRNumber), KindKnow, deskPayload(d)))
		case prTypeStaging:
			events = append(events, s.emit(StagingDeployed, productID,
				"staging deployed: "+ev.Repo+"@"+shortSHA(ev.Commit), KindKnow, deskPayload(d)))
		}
	}
	// The row now knows its reviewer card even when that card was planned just above.
	if len(planned) > 0 {
		rows = s.reviewRowLocked(m, ev)
		rows = withRows(rows, s.clearCapSkippedLocked(m.ID, ev.Org+"/"+ev.Repo, ev.PRNumber)...) // D-120
	}
	c := m.Clone()
	// Floor: ArcadeDB writes Task rows only for the desks a Result lists; without it the
	// cards planned here reached the database on the next mutation that carried one.
	if dropped {
		skipped = joinSkipped(skipped, skipAIOff)
		// Every card may have been dropped, with nothing left to say "planned".
		if len(planned) == 0 {
			rows = withRows(rows, s.clearCapSkippedLocked(m.ID, ev.Org+"/"+ev.Repo, ev.PRNumber)...)
		}
	}
	res = Result{Master: &c, NewEvents: events, PullRequests: rows, Skipped: skipped, Defects: closed,
		Floor: s.floor(), Toast: fmt.Sprintf("%d task(s) planned from %s on %s.", len(planned), ev.Type, ev.Repo)}
	return planned, existing, res, nil
}

// ownReviewFixLocked reports whether a merged pull request is one of GAOS's own
// review-fix drafts (a FixPR of a review defect). Caller holds s.mu.
func (s *MemStore) ownReviewFixLocked(productID string, ev PREvent) bool {
	for _, f := range s.fixPRs {
		if f.ProductID != productID || f.Number != ev.PRNumber || !strings.EqualFold(f.Repo, ev.Org+"/"+ev.Repo) {
			continue
		}
		// A revision's record names the agent's own pull request: its merge is a real one (D-112 §4.4).
		if d := s.defects[f.DefectKey]; d != nil && d.Kind == DefectKindReview && !isRevision(*d) {
			return true
		}
	}
	return false
}

// skippedUnassigned is the prefix of Result.Skipped when the assignment gate
// dropped a card: "unassigned:<role>[,<role>]".
const skippedUnassigned = "unassigned:"

// gateUnassigned drops the specs whose role does not run for the product and
// names the dropped roles, in order, once each. A reviewer card whose role is
// not assigned is re-roled to the first assigned reviewer role in the order of
// reviewerRoles (D-135), so a pull request is never left without a review only
// because of which files it changed; BR-61 holds, as the card's role is assigned.
// When no reviewer role is assigned the card is dropped as "unassigned:pr-reviewer".
func gateUnassigned(m Master, specs []prCardSpec) ([]prCardSpec, string) {
	if !m.AssignedSet {
		return specs, ""
	}
	kept := make([]prCardSpec, 0, len(specs))
	var gated []string
	for _, spec := range specs {
		if isPRReviewerRole(spec.Role) && !roleRuns(m, spec.Role) {
			for _, r := range reviewerRoles {
				if roleRuns(m, r) {
					spec.Role = r
					break
				}
			}
		}
		if roleRuns(m, spec.Role) {
			kept = append(kept, spec)
			continue
		}
		name := spec.Role
		if isPRReviewerRole(name) {
			name = roleReviewerLegacy
		}
		if !containsFold(gated, name) {
			gated = append(gated, name)
		}
	}
	if len(gated) == 0 {
		return kept, ""
	}
	return kept, skippedUnassigned + strings.Join(gated, ",")
}

// productOwns reports whether the product's repositories include owner/repo.
func productOwns(repos []string, owner, repo string) bool {
	pair := owner + "/" + repo
	for _, r := range repos {
		if strings.EqualFold(strings.TrimSpace(r), pair) {
			return true
		}
	}
	return false
}

// prSource is the slice of the GitHub client the flow needs.
type prSource interface {
	pullRequest(ctx context.Context, owner, repo string, number int) (ghPR, error)
	pullFiles(ctx context.Context, owner, repo string, number int) ([]ghFile, error)
}

// prFlow is the reader's consumer: it turns one pull-request event into the
// cards the work needs.
type prFlow struct {
	st Store
	gh prSource // nil: the fork check is skipped and only the event's draft flag is read
	// ctx holds the fetched pull request until the reviewer card is dispatched.
	ctx  *prContextCache
	logf func(string, ...any)
	// unitDefaults caches a repository's default branch for 10 minutes, for the
	// effective base of a unit check (D-105 §4.2).
	unitDefaults unitDefaultCache
	// The revision loop (D-112): the review token's reads, the source reader of
	// the review context, and the product's notice line. Nil: no revisions.
	rv       revisionReader
	src      codeSource
	notifyPR func(ctx context.Context, productID string, pr int, kind, text string)
	// Optional external coding policy catalog client (docs/designs/pr-coding-policy.md).
	policy *codingPolicyClient
	// D-152: tell sends one line to a product's default recipient; policyDown holds, by product, the catalogs whose
	// reviews wait, with the time of the last failure.
	tell       func(ctx context.Context, t TaskRecord, kind, text string)
	policyMu   sync.Mutex
	policyDown map[string]map[string]time.Time
	// Review now (D-143): the pull requests being started and the starts of the last minute.
	reviewMu     sync.Mutex
	reviewBusy   map[string]bool
	reviewStarts []time.Time
	// landed asks the forge whether a card's review is already on the pull request. Nil: it cannot be asked.
	landed func(ctx context.Context, owner, repo string, n int, cardID string) (bool, error)
	// posting reports whether a card's last run is still being read and posted (D-174). Nil: nothing posts.
	posting func(cardID string) bool
	// labels adds the label of the first review (D-158). Nil: none.
	labels *aiLabeler
	// The requested re-reviews (D-158), by pull request: those being weighed, the heads that were reviewed
	// already, and the last reason that was logged.
	reBusy, reHeads, reSaid sync.Map
}

// prAssociationOK reports whether the author's association may open cards.
func prAssociationOK(a string) bool {
	switch strings.ToUpper(a) {
	case "OWNER", "MEMBER", "COLLABORATOR", "":
		return true
	}
	return false
}

// prSourceRefused is why a pull request opens no card for where it comes from: "fork", "stranger",
// or "". While light workers are configured (D-149) its text reaches more machines, so a
// source repository or an author the forge does not name counts as one too.
func prSourceRefused(pr ghPR) string {
	strict, head := lightWorkersNamed(), pr.Head.Repo.FullName
	switch {
	case !prAllowForks() && (strict || head != "") && (head == "" || !strings.EqualFold(head, pr.Base.Repo.FullName)):
		return "fork"
	case !prAssociationOK(pr.AuthorAssociation), strict && pr.AuthorAssociation == "":
		return "stranger"
	}
	return ""
}

// flowOutcome is what the reader does with the cursor after an event (design §3.2).
type flowOutcome int

const (
	// flowDone: committed, or skipped on purpose -- the cursor may pass the event.
	flowDone flowOutcome = iota
	// flowRetry: a transient failure -- the cursor stays and the event comes back.
	flowRetry
)

// lookupTransient reports whether a GitHub lookup failure may pass on a retry:
// the network, a 5xx or a rate limit. A 403, 404, 410 or 422 will not.
func lookupTransient(err error) bool {
	var fr *forgeRefusal
	if errors.As(err, &fr) {
		return false // a GitLab refusal is deterministic (D-114)
	}
	var ge *ghError
	if errors.As(err, &ge) {
		return ge.Status >= 500 || ge.Status == http.StatusTooManyRequests
	}
	return true
}

// handle plans the cards for one event. It returns only after the cards are
// committed, so the reader saves its cursor past a frame only when it is safe
// (design §3.2). A store error is not retried: the projection already holds the
// change, so a replay would plan nothing; the poller repairs the state.
func (f *prFlow) handle(ctx context.Context, ev PREvent) flowOutcome {
	if ev.Type != prTypeOpened && ev.Type != prTypeMerged && ev.Type != prTypeReviewed && ev.Type != prTypeLabeled {
		return flowDone
	}
	masters, err := f.st.Masters(ctx)
	if err != nil {
		f.logf("prflow: the products could not be read: %v", err)
		return flowRetry
	}
	for _, m := range masters {
		if !productOwns(m.Repos, ev.Org, ev.Repo) {
			continue
		}
		if ev.Type == prTypeReviewed {
			return f.onReviewed(ctx, m, ev) // D-112
		}
		if ev.Type == prTypeLabeled { // D-158; the poll repeats what fails here
			if containsFold(reReviewLabels, ev.Label) {
				f.reReview(ctx, m, ev.Org, ev.Repo, ev.PRNumber, []string{ev.Label})
			}
			return flowDone
		}
		// D-114: a GitLab frame names its project id; it must be the entry's pinned one.
		if ev.ProjectID != 0 {
			if pc, ok := f.gh.(interface {
				checkGitLabProject(ctx context.Context, owner, repo string, id int64) error
			}); ok && forgeHas(f.gh, ev.Org+"/"+ev.Repo) {
				if err := pc.checkGitLabProject(ctx, ev.Org, ev.Repo, ev.ProjectID); err != nil {
					if lookupTransient(err) {
						f.logf("prflow: gitlab project check failed %s; retrying", ghErrorClass(err))
						return flowRetry
					}
					f.logf("prflow: skip %s", ghErrorClass(err))
					return flowDone
				}
			}
		}
		// D-165: only to save reads; the planner decides again under its lock.
		noReview := reviewOffFor(m, ev.Org, ev.Repo) && !ev.Asked
		// D-116: in a repository with an automation directory, a QA merge request
		// (every changed path inside the directory, no CI file) plans nothing, at open
		// and again at merge, before any unit watch is planted.
		if out, stop := f.classifyQA(ctx, m, &ev); stop {
			return out
		}
		var pr ghPR
		var mergedPR ghPR
		if ev.Type == prTypeMerged && forgeHas(f.gh, ev.Org+"/"+ev.Repo) {
			// The event alone never closes a review defect (D-102 §7): GitHub must agree.
			got, err := f.gh.pullRequest(ctx, ev.Org, ev.Repo, ev.PRNumber)
			if err == nil && got.Merged {
				ev.MergeChecked = true
			}
			mergedPR = got
			// D-149: with light workers a review at merge asks what a review at open asks.
			if ev.QA == QANo && lightWorkersNamed() {
				if err != nil && lookupTransient(err) {
					f.logf("prflow: merged pr-lookup-failed %s; retrying", ghErrorClass(err))
					return flowRetry
				}
				if why := prSourceRefused(got); err != nil || why != "" {
					f.logf("prflow: no review at merge: %s", cmp.Or(why, "pr-lookup"))
					ev.NoReview = true
				}
			}
			// D-168: only a review at merge needs the size of a merged pull request.
			if err == nil && ev.QA == QANo && !ev.NoReview && !noReview {
				if ev.Size, err = f.measure(ctx, ev.Org, ev.Repo, ev.PRNumber, got); err != nil {
					f.logf("prflow: size read %s; retrying", ghErrorClass(err))
					return flowRetry
				}
				noReview = ev.Size.huge()
			}
			// A watched repository's merge plants the watch of its unit check (D-105 §4.2).
			// Planting is idempotent, so a transient failure replays the event.
			if m.UnitChecks.Enabled && unitFixTarget(m, ev.Org+"/"+ev.Repo) {
				if err != nil && lookupTransient(err) {
					f.logf("prflow: unit-watch re-read %s; retrying", ghErrorClass(err))
					return flowRetry
				}
				f.plantUnitWatch(ctx, m, ev, got, err)
			}
		}
		if ev.Type == prTypeOpened && lightWorkersNamed() && !forgeHas(f.gh, ev.Org+"/"+ev.Repo) {
			// D-149: no forge says who the author is, which counts as a stranger here.
			f.logf("prflow: skip association")
			return flowDone
		}
		if ev.Type == prTypeOpened && forgeHas(f.gh, ev.Org+"/"+ev.Repo) && !ev.Draft {
			var err error
			pr, err = f.gh.pullRequest(ctx, ev.Org, ev.Repo, ev.PRNumber)
			switch {
			case err != nil && lookupTransient(err):
				f.logf("prflow: pr-lookup-failed %s; retrying", ghErrorClass(err))
				return flowRetry
			case err != nil:
				// The check could not be made; open nothing rather than spend on a stranger.
				f.logf("prflow: skip pr-lookup-%s", ghErrorClass(err))
				return flowDone
			case pr.Draft:
				ev.Draft = true
			case prSourceRefused(pr) == "fork":
				f.logf("prflow: skip fork")
				return flowDone
			case prSourceRefused(pr) != "":
				f.logf("prflow: skip association")
				return flowDone
			}
			// D-168: the size first, whoever reviews it.
			if !ev.Draft {
				if ev.Size, err = f.measure(ctx, ev.Org, ev.Repo, ev.PRNumber, pr); err != nil {
					f.logf("prflow: size read %s; the totals for now", ghErrorClass(err))
					ev.Size = sizeByTotals(pr)
					ev.Size.Of = sizeProvisional
				}
				noReview = noReview || (ev.Size.huge() && !ev.Asked)
			}
			// D-135: the reviewer role follows the changed files; read here, outside the store lock.
			if !noReview {
				if out, stop := f.classifyReviewerRole(ctx, m, &ev); stop {
					return out
				}
			}
		}
		planned, existing, res, err := f.st.PlanPullRequestCards(ctx, m.ID, ev)
		if err == nil && res.Skipped != "" {
			f.logf("prflow: skip %s", res.Skipped)
		}
		// D-133: a dropped review card does not drop the pull request's own record; the merge
		// write-back needs the task code its template names.
		if err == nil && len(planned) == 0 && (strings.Contains(res.Skipped, skipAIOff) || strings.Contains(res.Skipped, skippedRepoReview) || strings.Contains(res.Skipped, skippedHuge)) {
			f.recordTemplate(ctx, m.ID, ev, pr.Body)
		}
		if ev.Size.Of != "" && ev.Type == prTypeOpened {
			if ev.Size.Class != prNormal {
				f.logf("prflow: %s is %s: %d line(s), %d file(s)", aiPRRef(ev.Org+"/"+ev.Repo, ev.PRNumber), ev.Size.Class, ev.Size.Lines, ev.Size.Files)
			}
			f.labelSize(ctx, m.ID, ev.Org, ev.Repo, ev.PRNumber, prAILabels(pr))
		}
		switch {
		case errors.Is(err, ErrPRSkipped):
			f.logf("prflow: skip %s", strings.TrimPrefix(err.Error(), ErrPRSkipped.Error()+": "))
		case err != nil:
			f.logf("prflow: planning failed: %v", err)
		case res.Capped:
			f.logf("prflow: skip cap")
		case len(planned) > 0:
			f.logf("prflow: planned %d card(s) on %s", len(planned), m.ID)
			if ev.Type == prTypeOpened && forgeHas(f.gh, ev.Org+"/"+ev.Repo) {
				// D-158: before the review can start, so the label says it is coming.
				if _, ok := f.reviewCard(ctx, m.ID, ev.Key(prJobReviewer)); ok {
					f.labels.add(ctx, m.ID, ev.Org, ev.Repo, ev.PRNumber, LabelAIInitialReview)
				}
			}
			if ev.Type == prTypeOpened && !noReview && forgeHas(f.gh, ev.Org+"/"+ev.Repo) && f.ctx != nil {
				f.fetchContext(ctx, ev, pr, f.cardRole(ctx, m.ID, ev.Key(prJobReviewer)))
			}
			// A review planned at merge (D-116) reads the merged pull request's diff.
			if ev.Type == prTypeMerged && ev.QA == QANo && !ev.NoReview && !noReview && forgeHas(f.gh, ev.Org+"/"+ev.Repo) && f.ctx != nil {
				f.fetchContextKey(ctx, ev.Key(prJobReviewerMerged), ev.Org, ev.Repo, ev.PRNumber, mergedPR, "")
			}
			f.recordTemplate(ctx, m.ID, ev, pr.Body)
		case len(existing) > 0:
			f.logf("prflow: duplicate")
		}
		// Brain Town sends pr.opened for a draft marked ready too: a label that waited for that asks
		// now, not at the next poll (D-158).
		if labels := prAILabels(pr); ev.Type == prTypeOpened && !ev.Draft &&
			(containsFold(labels, LabelReReview1) || containsFold(labels, LabelReReview2)) {
			f.reReview(ctx, m, ev.Org, ev.Repo, ev.PRNumber, labels)
		}
		return flowDone
	}
	f.logf("prflow: no product owns this repository; skipped")
	return flowDone
}

// recordTemplate records what an opened pull request's template says, for a product that reads it.
func (f *prFlow) recordTemplate(ctx context.Context, productID string, ev PREvent, body string) {
	if ev.Type != prTypeOpened || !forgeHas(f.gh, ev.Org+"/"+ev.Repo) || !templateProducts()[productID] {
		return
	}
	key := pullRequestKey(productID, ev.Org+"/"+ev.Repo, ev.PRNumber)
	if _, _, err := f.st.ApplyBundleLinks(ctx, productID, key, parsePRTemplate(body), time.Now().Unix()); err != nil && !errors.Is(err, ErrNotFound) {
		f.logf("prflow: the template could not be recorded: %v", err)
	}
}

// labelFamily is the part of a label before the colon: one label per family.
func labelFamily(l string) string {
	if i := strings.Index(l, ":"); i > 0 {
		return l[:i]
	}
	return l
}

// actorAlias is the alias an event names for a signed-in account: the local
// part of the address, as a slug. The address itself never reaches an event.
func actorAlias(email string) string {
	if i := strings.Index(email, "@"); i > 0 {
		email = email[:i]
	}
	return sanitizeIDPart(email)
}

// SetTaskLabel changes a card's label (D-088). The new label replaces the one
// the card holds in the same family, so `pr-review:*` labels exclude each
// other. A label outside the vocabulary is refused. The change is a state
// change, so it is an event (BR-02) naming the actor's alias.
func (s *MemStore) SetTaskLabel(ctx context.Context, productID, taskID, label, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setTaskLabelLocked(productID, taskID, label, actor)
}

func (s *MemStore) setTaskLabelLocked(productID, taskID, label, actor string) (Result, error) {
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	if !ValidLabel(label) {
		return Result{}, reject("That label is not one of: " + strings.Join(labelOrder, ", ") + ".")
	}
	if labelFamily(label) == labelFamilyDefect {
		return Result{}, reject("The defect labels are set by the planner only.")
	}
	if labelFamily(label) == labelFamilySource {
		return Result{}, reject("The source labels are set by the planner only.")
	}
	if labelFamily(label) == labelFamilyE2EKind {
		return Result{}, reject("The repository-kind labels are set by the planner only.")
	}
	var t *TaskRecord
	for i := range s.tasks {
		if s.tasks[i].ID == taskID && s.tasks[i].DeskID == productID {
			t = &s.tasks[i]
		}
	}
	if t == nil {
		return Result{}, ErrNotFound
	}
	fam := labelFamily(label)
	old := ""
	kept := make([]string, 0, len(t.Labels)+1)
	for _, l := range t.Labels {
		if labelFamily(l) == fam {
			old = l
			continue
		}
		kept = append(kept, l)
	}
	if old == label {
		return Result{}, nil
	}
	t.Labels = normalizeLabels(append(kept, label))
	idx := s.deskIdxByID(productID)
	p := deskPayload(s.desks[idx])
	p.Actor = actorAlias(actor)
	p.Reason = old + "→" + label
	p.Rule = "label"
	ev := s.emit(TaskLabeled, productID, "label "+taskID+": "+old+" → "+label+" by "+p.Actor, KindInfo, p)
	c := m.Clone()
	return Result{Master: &c, NewEvents: []Event{ev}, Toast: "Label set to " + label + "."}, nil
}

// RulePRResolved names the actor of the move that ends a pull-request card.
const RulePRResolved = "pr-flow"

// resolveFrom is, per target, the statuses ResolvePRCard may move a card from.
// The QA tool's report must never override a person: a card an operator
// blocked or canceled stays where they put it, and a finished card never comes
// back. The runner walks the machine because an e2e card never ran through an
// agent; every hop is a TaskMoved naming the rule "pr-flow", so the stream shows
// who moved it (D-088, D-089).
var resolveFrom = map[string][]string{
	StatusRunning:       {StatusPending, StatusReady, StatusRunning, StatusAwaitingInput},
	StatusAwaitingInput: {StatusRunning},
	StatusBlocked:       {StatusPending, StatusReady, StatusReview}, // a fix that GAOS refuses ends BLOCKED
	StatusDone:          {StatusPending, StatusReady, StatusRunning, StatusReview},
	StatusFailed:        {StatusPending, StatusReady, StatusDispatched, StatusRunning, StatusReview, StatusAwaitingInput, StatusBlocked},
}

// ResolvePRCard moves a pull-request card to RUNNING, AWAITING_INPUT, BLOCKED,
// DONE or FAILED and records why on the card (D-088). A target outside those,
// a card that is not a PR card, or a start state the table above does not
// allow is refused.
func (s *MemStore) ResolvePRCard(ctx context.Context, productID, taskID, to, reason string) (Result, error) {
	if _, ok := resolveFrom[to]; !ok {
		return Result{}, reject("A pull-request card moves to RUNNING, AWAITING_INPUT, BLOCKED, DONE or FAILED.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	t := s.taskByIDLocked(taskID)
	if t == nil || t.DeskID != productID || t.DedupKey == "" {
		return Result{}, ErrNotFound
	}
	evs, err := s.resolveCardLocked(t, to, reason, RulePRResolved)
	if err != nil {
		return Result{}, err
	}
	c := m.Clone()
	return Result{Master: &c, NewEvents: evs, Floor: s.floor()}, nil
}

// resolveCardLocked walks a card to a status resolveFrom allows and records why
// on it. rule names the actor of every hop. The guarantees of ResolvePRCard
// hold for every caller: a card an operator blocked or canceled stays there and
// a finished card never comes back.
func (s *MemStore) resolveCardLocked(t *TaskRecord, to, reason, rule string) ([]Event, error) {
	// A held unit-test card moves only by an auto-fix admin's hand (D-105 §7.3).
	if t.Status == StatusBlocked && t.BlockReason == ReasonUnitHeld {
		return nil, reject("The card is held for an auto-fix admin; it does not move to " + to + ".")
	}
	allowed := false
	for _, from := range resolveFrom[to] {
		allowed = allowed || from == t.Status
	}
	if !allowed {
		return nil, reject("The card is " + t.Status + "; it does not move to " + to + " from there.")
	}
	path := statusPath(t.Status, to)
	if path == nil {
		return nil, reject("The card cannot move to " + to + " from " + t.Status + ".")
	}
	t.BlockReason = reason
	var evs []Event
	for _, step := range path {
		mv, ok := s.moveTaskLocked(t.ID, step, rule)
		if !ok {
			return nil, reject("The card cannot move to " + step + " from " + t.Status + ".")
		}
		evs = append(evs, mv)
	}
	return evs, nil
}

// statusPath is the shortest run of legal moves from one status to another,
// excluding the start and including the end. A card the QA-tool job runner
// drives never ran through an agent, so it walks the machine instead of
// jumping it. nil means there is no path.
func statusPath(from, to string) []string {
	if from == to {
		return []string{}
	}
	prev := map[string]string{from: ""}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nx := range taskTransitions[cur] {
			if _, seen := prev[nx]; seen {
				continue
			}
			// A walk never passes through a finished state.
			if nx != to && (nx == StatusDone || nx == StatusFailed || nx == StatusCanceled) {
				continue
			}
			prev[nx] = cur
			if nx == to {
				var rev []string
				for at := to; at != from; at = prev[at] {
					rev = append(rev, at)
				}
				for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
					rev[i], rev[j] = rev[j], rev[i]
				}
				return rev
			}
			queue = append(queue, nx)
		}
	}
	return nil
}

// fetchContext reads the pull request's diff and keeps it for the reviewer.
// The title is untrusted. Values that look like a password are hidden (D-183), and the egress pass screens the
// packet it all ends up in.
func (f *prFlow) fetchContext(ctx context.Context, ev PREvent, pr ghPR, role string) {
	f.fetchContextKey(ctx, ev.Key(prJobReviewer), ev.Org, ev.Repo, ev.PRNumber, pr, role)
}

// fetchContextKey is fetchContext for any reviewer card's key (a re-review's too, D-112).
func (f *prFlow) fetchContextKey(ctx context.Context, key, owner, repo string, n int, pr ghPR, role string) bool {
	pc, ok := f.readContext(ctx, key, owner, repo, n, pr, role)
	if ok {
		f.ctx.put(key, pc)
	}
	return ok
}

// readContext reads what the reviewer of the card with this key is given, and caches nothing.
func (f *prFlow) readContext(ctx context.Context, key, owner, repo string, n int, pr ghPR, role string) (prContext, bool) {
	files, err := f.gh.pullFiles(ctx, owner, repo, n)
	if err != nil {
		f.logf("prflow: the diff could not be read: %s", ghErrorClass(err))
		return prContext{}, false
	}
	files, hidden, added := hideInFiles(files) // D-183
	title, inTitle := hideInText(pr.Title)
	body, inBody := hideInText(pr.Body)
	diff, rendered := renderDiffN(files)
	pc := prContext{
		Title: title, Body: body, Author: pr.User.Login, Diff: diff, HeadSHA: pr.Head.SHA,
		Hidden: hidden + inTitle + inBody, HiddenAdded: added,
		Lines: diffLines(files), Whole: diffWhole(files, rendered, pr.ChangedFiles) && len(added) == 0,
	}
	if pc.Hidden > 0 {
		f.logf("prflow: %s: %d value(s) that look like a password hidden from the reviewer, %d on added lines", key, pc.Hidden, len(added))
	}
	// The files name no commit: only a pull request that is the same afterwards says which one they show.
	now, err := f.gh.pullRequest(ctx, owner, repo, n)
	pc.Moved = err != nil || now.Head.SHA != pr.Head.SHA || now.Base.Ref != pr.Base.Ref || now.ChangedFiles != pr.ChangedFiles
	// D-136, D-143: the catalog follows the repository, then the card's final role (policyKindFor).
	facts, err := f.policyFacts(ctx, owner, repo, role)
	if err != nil {
		f.logf("prflow: the review waits: %v", err)
		return prContext{}, false
	}
	if facts != nil {
		pc.CodingPolicyMD, pc.PolicyDocsBase, pc.PolicyRequired = facts.MD, facts.DocsBase, true
		pc.PolicyIDs, pc.PolicyKind = facts.IDs, facts.Kind
		if ps, err := f.st.PolicyProposals(ctx); err == nil {
			pc.KnownGaps = knownGapsPart(ps, facts.Owner, facts.Kind)
		}
	}
	if job := keyJob(key); isReviewerJob(job) && job != prJobReviewer {
		if pr.Number == 0 {
			pr.Number = n
		}
		product, _, _ := f.repoKind(ctx, owner, repo)
		if round := requestedRound(ctx, f.st, product, owner, repo, key, pr); round > 0 {
			pc.Earlier, pc.Points, pc.PointsWhole = f.earlierPoints(ctx, product, owner+"/"+repo, n, round)
		}
	}
	return pc, true
}

// repoKind returns the product that owns owner/repo (the first that lists it), the repository's configured
// RepoKind there, or "", and whether it is an automation-only repository there (automationRepo).
func (f *prFlow) repoKind(ctx context.Context, owner, repo string) (productID, kind string, autoOnly bool) {
	ms, err := f.st.Masters(ctx)
	if err != nil {
		return "", "", false
	}
	for _, m := range ms {
		if productOwns(m.Repos, owner, repo) {
			return m.ID, repoKindFor(m, owner, repo), automationRepo(m, owner+"/"+repo)
		}
	}
	return "", "", false
}

// prWarmMax bounds the GitHub reads of one warm pass.
const prWarmMax = 5

// warmContexts fills the context of every pending or ready reviewer card that has
// none -- after a restart, or a re-review GAOS planned itself (D-112 §4.6, G2). It
// runs on the auto-fix ticker, outside every store lock; the packet hook stays a
// cache read. It answers how many it filled.
func (f *prFlow) warmContexts(ctx context.Context) int {
	if f == nil || f.gh == nil || f.ctx == nil {
		return 0
	}
	fl, err := f.st.Snapshot(ctx)
	if err != nil || fl.Stats.Replay {
		return 0
	}
	n := 0
	for _, d := range fl.Desks {
		cards, err := f.st.PRCards(ctx, d.ID)
		if err != nil {
			continue
		}
		for _, c := range cards {
			if n >= prWarmMax {
				return n
			}
			if !isPRReviewerRole(c.Role) || (c.Status != StatusPending && c.Status != StatusReady) {
				continue
			}
			if _, ok := f.ctx.get(c.DedupKey); ok {
				continue
			}
			owner, repo, num, ok := prKeyParts(c.DedupKey)
			if !ok {
				continue
			}
			if f.waitsForPolicy(ctx, owner, repo, policyRetryEvery) {
				continue // its catalog was just asked for; the other cards go on
			}
			pr, err := f.gh.pullRequest(ctx, owner, repo, num)
			if err != nil {
				f.logf("prflow: warm %s: %s", c.ID, ghErrorClass(err))
				n++
				continue
			}
			if lightWorkersNamed() && prSourceRefused(pr) != "" {
				// D-149: a card from before the setting. Without its context it does not start.
				logOnce(fmt.Sprintf("prflow: %s is not started: with light workers named, its pull request counts as a %s's", c.ID, prSourceRefused(pr)))
				n++
				continue
			}
			if f.fetchContextKey(ctx, c.DedupKey, owner, repo, num, pr, c.Role) || f.waitsForPolicy(ctx, owner, repo, policyRetryEvery) {
				n++
			}
		}
	}
	return n
}

// prContextReady says whether a reviewer card's context is cached; main sets it to
// the flow's cache. An unattended start waits for it (D-112 §4.6).
var prContextReady = func(key string) bool { return true }

// isReviewerJob reports a reviewer card's job: pr-reviewer, or a re-review's
// pr-reviewer-r<k> (D-112 §4.5).
func isReviewerJob(job string) bool {
	if job == prJobReviewer {
		return true
	}
	rest, ok := strings.CutPrefix(job, prJobReviewer+"-r")
	if !ok || rest == "" {
		return false
	}
	_, err := strconv.Atoi(rest)
	return err == nil
}

// keyJob is the job a card key ends with.
func keyJob(key string) string { return key[strings.LastIndex(key, ":")+1:] }

// PRCards are a product's pull-request cards, as copies.
func (s *MemStore) PRCards(ctx context.Context, productID string) ([]TaskRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []TaskRecord
	for _, t := range s.tasks {
		if t.DeskID == productID && t.DedupKey != "" {
			out = append(out, t.Clone())
		}
	}
	return out, nil
}

// RuleSecretHeld is the reason a review card carries when its reply held a
// secret: it is never finished by a merge (design §3.1).
const RuleSecretHeld = "secret-held"

// reviewNeverCloses reports a held card that only a person ends: a secret, an attempt to instruct the
// reviewer, or a serious finding that could not be recorded.
func reviewNeverCloses(reason string) bool {
	return reason == RuleSecretHeld || strings.HasPrefix(reason, reasonInjection) || strings.Contains(reason, reasonGapLost)
}

// finishMergedReviewLocked moves t, a pr-reviewer card in REVIEW, to DONE with
// rule pr-merged. Any other status, a secret hold, a detected attempt to instruct the reviewer
// or a serious finding that could not be recorded (D-152) moves nothing.
func (s *MemStore) finishMergedReviewLocked(t *TaskRecord) []Event {
	if t == nil || !isPRReviewerRole(t.Role) || t.Status != StatusReview || reviewNeverCloses(t.BlockReason) {
		return nil
	}
	reason := reasonPRMerged
	if reviewPosted(t.BlockReason) {
		reason = t.BlockReason + "; " + reasonPRMerged // the post stays on record
	}
	evs, err := s.resolveCardLocked(t, StatusDone, reason, RulePRMerged)
	if err != nil {
		return nil
	}
	return evs
}

// FinishMergedReviews finishes every REVIEW pr-reviewer card whose pull request
// row is merged. The poller calls it every tick: a review that was RUNNING when
// its pull request merged reaches REVIEW after the row went final, and no poll of
// the row comes again (design §3.1).
func (s *MemStore) FinishMergedReviews(ctx context.Context) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var evs []Event
	for i := range s.tasks {
		t := &s.tasks[i]
		if !isPRReviewerRole(t.Role) || t.Status != StatusReview || t.DedupKey == "" {
			continue
		}
		owner, repo, n, ok := prKeyParts(t.DedupKey)
		if !ok {
			continue
		}
		row, ok := s.pullRequests[pullRequestKey(t.DeskID, owner+"/"+repo, n)]
		if !ok || row.State != PRStateMerged {
			continue
		}
		evs = append(evs, s.finishMergedReviewLocked(t)...)
	}
	if len(evs) == 0 {
		return Result{}, nil
	}
	return Result{NewEvents: evs, Floor: s.floor()}, nil
}

// HoldReview sets pr-review:needs-manual and why on one card, in one TaskLabeled
// event. The reason is RuleSecretHeld or another a merge never finishes (finishMergedReviewLocked), or that
// the review was posted. Holding a held card again rewrites the reason.
func (s *MemStore) HoldReview(ctx context.Context, productID, taskID, reason string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.setTaskLabelLocked(productID, taskID, LabelPRReviewNeedsManual, "gaos")
	if err != nil {
		return res, err
	}
	t := s.taskByIDLocked(taskID)
	if t == nil || t.DeskID != productID {
		return Result{}, ErrNotFound
	}
	t.BlockReason = reason
	if res.Master == nil {
		if m := s.masterPtr(productID); m != nil {
			c := m.Clone()
			res.Master = &c
		}
	}
	res.Floor = s.floor()
	return res, nil
}

// errGitHubOff answers prepare when no GitHub client is configured.
var errGitHubOff = errors.New("the GitHub client is off")

// prepare reads a pull request and applies the flow's gates -- draft, fork, stranger -- for a
// caller that is not Brain Town (D-099). skip names the gate that refused, "" when none did.
func (f *prFlow) prepare(ctx context.Context, owner, repo string, n int) (ghPR, string, error) {
	if f == nil || !forgeHas(f.gh, owner+"/"+repo) {
		return ghPR{}, "", errGitHubOff
	}
	pr, err := f.gh.pullRequest(ctx, owner, repo, n)
	switch {
	case err != nil:
		return ghPR{}, "", err
	case pr.Draft:
		return pr, "draft", nil
	}
	return pr, prSourceRefused(pr), nil
}

// reviewerAutoStart reports whether a reviewer card starts unattended (D-112 §4.7,
// amends BR-56): the product's assignments are configured, the reviewer role runs,
// and the product is listed in GAOS_API_AUTORUN_PRODUCTS. apiAutoPass's claim
// checks all of it again at start.
func reviewerAutoStart(m Master, role string) bool {
	return isPRReviewerRole(role) && m.AssignedSet && roleRuns(m, role) && autorunProducts()[m.ID]
}

// reReviewCardsLocked are a pull request's re-review cards (D-112 §4.5). s.mu is held.
func (s *MemStore) reReviewCardsLocked(productID string, ev PREvent) []*TaskRecord {
	prefix := ev.Key(prJobReviewer) + "-r"
	var out []*TaskRecord
	for i := range s.tasks {
		t := &s.tasks[i]
		if t.DeskID == productID && strings.HasPrefix(t.DedupKey, prefix) && isReviewerJob(keyJob(t.DedupKey)) {
			out = append(out, t)
		}
	}
	return out
}
