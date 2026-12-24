package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The revision loop (D-112, docs/designs/pr-revision-loop.md).
//
// On an agent's pull request -- labelled ai-assisted, or opened by GAOS -- an
// actionable review becomes a revision round: a review defect with its own key
// whose fix is a fast-forward of the pull request's own head branch. GAOS then
// reviews again, until nothing is left, a person takes over, or ReviseCap.

// LabelAIAssisted marks an agent's pull request. GAOS writes it on its own fix
// pull requests (fixPRLabels) and reads it here.
const LabelAIAssisted = "ai-assisted"

// revisionPrefix starts a revision's case id: revise:r<k>:<owner/repo>#<n>. The
// pull request number stays after the last '#', so reviewNumber reads it.
const revisionPrefix = "revise:"

// revisionCaseID is round k's case id.
func revisionCaseID(owner, repo string, n, k int) string {
	return revisionPrefix + "r" + strconv.Itoa(k) + ":" + strings.ToLower(owner+"/"+repo) + "#" + strconv.Itoa(n)
}

// revisionDefectKey is round k's defect key.
func revisionDefectKey(productID, owner, repo string, n, k int) string {
	return productID + "/" + revisionCaseID(owner, repo, n, k)
}

// isRevision reports whether a defect is a revision round.
func isRevision(d Defect) bool { return strings.HasPrefix(d.CaseID, revisionPrefix) }

// isRevisionKey reports whether a defect key is a revision round's.
func isRevisionKey(key string) bool { return strings.Contains(key, "/"+revisionPrefix) }

// revisionRound is the round a revision's case id names, 0 if none.
func revisionRound(d Defect) int {
	if !isRevision(d) {
		return 0
	}
	rest := strings.TrimPrefix(d.CaseID, revisionPrefix+"r")
	i := strings.Index(rest, ":")
	if i <= 0 {
		return 0
	}
	k, err := strconv.Atoi(rest[:i])
	if err != nil || k <= 0 {
		return 0
	}
	return k
}

// revisionPR reports the repository (owner/repo, lower case) and the number a
// revision's case id names.
func revisionPR(d Defect) (string, int) {
	rest := strings.TrimPrefix(d.CaseID, revisionPrefix)
	i := strings.Index(rest, ":")
	h := strings.LastIndex(rest, "#")
	if i < 0 || h < i {
		return "", 0
	}
	n, _ := strconv.Atoi(rest[h+1:])
	return rest[i+1 : h], n
}

// ---------------------------------------------------------------- markers

// markerHash is an opaque reference to a card or a defect key: the first 16 hex
// characters of its sha256. The id itself -- which names the product -- never
// reaches GitHub (§4.6).
func markerHash(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])[:16]
}

var (
	reviewMarkerRe   = regexp.MustCompile(`<!--\s*gaos-review\s+([0-9a-f]{16})\s+sev=([a-z]+)\s*-->`)
	anyGAOSMarkerRe  = regexp.MustCompile(`(?i)<!--\s*gaos-[a-z]+[^>]*-->`)
	revisionMarkerRe = regexp.MustCompile(`<!--\s*gaos-revision\s+([0-9a-f]{16})\s*-->`)
)

// reviewMarker is the hidden line every GAOS review ends with.
func reviewMarker(cardID, severity string) string {
	return "\n\n<!-- gaos-review " + markerHash(cardID) + " sev=" + severity + " -->"
}

// revisionMarker is the hidden line a revision's comment ends with.
func revisionMarker(id string) string {
	return "\n\n<!-- gaos-revision " + markerHash(id) + " -->"
}

// stripMarkers removes every GAOS marker-shaped string from a body, so an agent
// (or the diff it read) cannot plant one.
func stripMarkers(body string) string {
	for { // taking one out can join the two halves of another
		next := anyGAOSMarkerRe.ReplaceAllString(body, "")
		if next == body {
			return strings.TrimSpace(body)
		}
		body = next
	}
}

// parseReviewMarker reads the LAST review marker of a body. The caller honours it
// only on a review whose author is the review token's own login (§4.3).
func parseReviewMarker(body string) (hash, severity string, ok bool) {
	all := reviewMarkerRe.FindAllStringSubmatch(body, -1)
	if len(all) == 0 {
		return "", "", false
	}
	m := all[len(all)-1]
	if prSeverityRank(m[2]) < 0 {
		return "", "", false
	}
	return m[1], m[2], true
}

// hasRevisionMarker reports whether a body carries the revision marker of id.
func hasRevisionMarker(body, id string) bool {
	want := markerHash(id)
	for _, m := range revisionMarkerRe.FindAllStringSubmatch(body, -1) {
		if m[1] == want {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- the agent author

// prHasLabel reports whether a pull request carries a label.
func prHasLabel(pr ghPR, name string) bool {
	for _, l := range pr.Labels {
		if strings.EqualFold(l.Name, name) {
			return true
		}
	}
	return false
}

// fixPRLister is the store's FixPR read.
type fixPRLister interface {
	FixPRs(ctx context.Context, productID string) ([]FixPR, error)
}

// agentAuthored reports whether a pull request's author is an agent (§3 decision
// 1): it carries ai-assisted, or GAOS opened it -- a FixPR that is not a revision,
// on a gaos/fix- branch, naming this repository, number and head branch. A
// revision's own record never counts, so removing the label stops the loop.
func agentAuthored(ctx context.Context, st fixPRLister, productID, owner, repo string, pr ghPR) bool {
	// D-169: the unit-test builder's drafts are held to its own checks, which a revision would not repeat.
	if strings.HasPrefix(pr.Head.Ref, unitRefPrefix) {
		return false
	}
	if prHasLabel(pr, LabelAIAssisted) {
		return true
	}
	if st == nil {
		return false
	}
	recs, err := st.FixPRs(ctx, productID)
	if err != nil {
		return false
	}
	return gaosOpened(recs, owner, repo, pr)
}

// gaosOpened is agentAuthored's record test.
func gaosOpened(recs []FixPR, owner, repo string, pr ghPR) bool {
	for _, f := range recs {
		if isRevisionKey(f.DefectKey) || !strings.HasPrefix(f.Branch, fixRefPrefix) {
			continue
		}
		if f.Number == pr.Number && pr.Number > 0 && strings.EqualFold(f.Repo, owner+"/"+repo) && f.Branch == pr.Head.Ref {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- the store

// The refusal classes of a revision (§4.2 step 0). Each is logged as "revise: <class>".
const (
	ReviseOff          = "off"
	ReviseUnassigned   = "unassigned"
	ReviseAutoFixOff   = "autofix-off"
	ReviseNotTarget    = "not-target"
	ReviseDailyCap     = "daily-cap"
	ReviseRoundOpen    = "round-open"
	ReviseCapReached   = "cap"
	RuleReviseNoChange = "revise-no-change"
	RuleRevisionPushed = "revision-pushed"
)

// revisionDefectsLocked are a pull request's revision rounds. s.mu is held.
func (s *MemStore) revisionDefectsLocked(productID, owner, repo string, n int) []*Defect {
	want := strings.ToLower(owner + "/" + repo)
	var out []*Defect
	for _, d := range s.defects {
		if d.ProductID != productID || !isRevision(*d) {
			continue
		}
		if r, num := revisionPR(*d); r == want && num == n {
			out = append(out, d)
		}
	}
	return out
}

// pushedRounds counts the rounds that pushed a commit: those with a record.
func pushedRounds(ds []*Defect) int {
	n := 0
	for _, d := range ds {
		if d.FixPR != "" {
			n++
		}
	}
	return n
}

// revisionRefusalLocked is §4.2 step 0, read under the lock. "" = go on.
func (s *MemStore) revisionRefusalLocked(m *Master, repo string, n int, now int64) string {
	af := m.AutoFix
	owner, name, _ := ghOwnerRepo(repo)
	switch {
	case af.ReviseCap <= 0:
		return ReviseOff
	case !m.AssignedSet || !roleAssigned(*m, "fixer"):
		return ReviseUnassigned
	case !af.Enabled:
		return ReviseAutoFixOff
	case !containsFold(af.TargetRepos, repo) || automationRepo(*m, repo):
		return ReviseNotTarget
	}
	planned := 0
	for _, d := range s.defects {
		if d.ProductID == m.ID && d.Kind == DefectKindReview && d.FirstSeen/86400 == now/86400 {
			planned++
		}
	}
	if planned >= af.ReviewCap() || s.newKeysTodayLocked(m.ID, now) >= defectMaxNewKeys {
		return ReviseDailyCap
	}
	ds := s.revisionDefectsLocked(m.ID, owner, name, n)
	for _, d := range ds {
		if !defectFinal(d.State) && d.FixPR == "" {
			return ReviseRoundOpen
		}
	}
	if pushedRounds(ds) >= af.ReviseCap {
		return ReviseCapReached
	}
	return ""
}

// RevisionRefusal is step 0 without a GitHub call: "" or the refusal class.
func (s *MemStore) RevisionRefusal(ctx context.Context, productID, repo string, n int) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.masterPtr(productID)
	if m == nil {
		return ReviseOff
	}
	return s.revisionRefusalLocked(m, repo, n, autoFixNow())
}

func (s *ArcadeStore) RevisionRefusal(ctx context.Context, productID, repo string, n int) string {
	return s.proj.RevisionRefusal(ctx, productID, repo, n)
}

func (readOnly) RevisionRefusal(context.Context, string, string, int) string { return ReviseOff }

// HandledReviews are the review ids a pull request's rounds already answered.
func (s *MemStore) HandledReviews(ctx context.Context, productID, repo string, n int) (map[int64]bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	owner, name, _ := ghOwnerRepo(repo)
	out := map[int64]bool{}
	for _, d := range s.revisionDefectsLocked(productID, owner, name, n) {
		for _, id := range strings.Split(d.ReviseReviews, ",") {
			if v, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64); err == nil {
				out[v] = true
			}
		}
	}
	return out, nil
}

func (s *ArcadeStore) HandledReviews(ctx context.Context, productID, repo string, n int) (map[int64]bool, error) {
	return s.proj.HandledReviews(ctx, productID, repo, n)
}

func (readOnly) HandledReviews(context.Context, string, string, int) (map[int64]bool, error) {
	return map[int64]bool{}, nil
}

// RevisionIn is one round to plan: the pull request's review context and the
// review ids it answers.
type RevisionIn struct {
	ReviewDefectIn
	ReviewIDs []int64
}

// PlanRevision records the next round and plans its fix card in one mutation
// (§4.2 step 6). A refusal is not an error: Result.Skipped carries "; <class>".
func (s *MemStore) PlanRevision(ctx context.Context, productID string, in RevisionIn) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	owner, repo, ok := ghOwnerRepo(in.Repo)
	if !ok || in.Number <= 0 || !baseBranchRe.MatchString(in.Branch) || !shaRe.MatchString(in.HeadSHA) || len(in.ReviewIDs) == 0 {
		return Result{}, reject("a revision needs owner/repo, a number, a branch, a head sha and a review")
	}
	now := autoFixNow()
	if why := s.revisionRefusalLocked(m, in.Repo, in.Number, now); why != "" {
		return Result{Skipped: "; " + why}, nil
	}
	if why := s.reviewPlanRefusalLocked(m, in.Repo, in.Branch, now); why != "" {
		return Result{Skipped: why}, nil
	}
	k := len(s.revisionDefectsLocked(productID, owner, repo, in.Number)) + 1
	key := revisionDefectKey(productID, owner, repo, in.Number, k)
	if _, exists := s.defects[key]; exists {
		return Result{Skipped: "; revision already planned"}, nil
	}
	if !s.aiEnabled() { // D-133: the review ids stay unhandled, so a later review carries them
		return Result{NewEvents: s.aiDropLocked(productID, aiReview, aiPRRef(in.Repo, in.Number), "fixer"),
			Skipped: "; " + skipAIOff}, nil
	}
	ids := make([]string, 0, len(in.ReviewIDs))
	for _, id := range in.ReviewIDs {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	_, ex, withheld := screenDefectText("", in.Excerpt)
	ref := owner + "/" + repo + "#" + strconv.Itoa(in.Number)
	d := &Defect{
		Key: key, ProductID: productID, CaseID: revisionCaseID(owner, repo, in.Number, k), Kind: DefectKindReview,
		AutomationType: "be",
		Title:          prTitle("Revision r"+strconv.Itoa(k)+" of "+ref, key), Excerpt: ex, ExcerptWithheld: withheld,
		Repo: in.Repo, TargetRepos: []string{in.Repo}, Files: append([]string(nil), in.Files...),
		FirstSeen: now, LastSeen: now, Gen: 1, Difficulty: "easy", Class: RuleReview, State: DefectStateTriaged,
		ReviewBranch: in.Branch, ReviewHead: strings.ToLower(in.HeadSHA), Context: in.Context.Clone(),
		ReviseReviews: strings.Join(ids, ","),
	}
	s.defects[key] = d
	evs := []Event{
		s.defectEventLocked(DefectReported, productID, "defect reported: "+d.Ref()+" (revision r"+strconv.Itoa(k)+")", KindInfo,
			EventPayload{Task: key, Rule: DefectKindReview, To: DefectStateOpen, Reason: "revision"}),
		s.defectEventLocked(DefectTriaged, productID, "defect triaged: "+d.Ref()+" easy (revision)", KindInfo,
			EventPayload{Task: key, Rule: RuleReview, To: "easy"}),
	}
	_, planned := s.planDefectCardLocked(d, defectJobFix, StatusPending, "", LabelDefectEasy,
		planOpts{Title: "Revise " + ref + " (round " + strconv.Itoa(k) + ")", Rule: RuleReview})
	evs = append(evs, planned...)
	return Result{NewEvents: evs, Defects: []Defect{d.Clone()}, Toast: "Revision planned."}, nil
}

func (s *ArcadeStore) PlanRevision(ctx context.Context, productID string, in RevisionIn) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.PlanRevision(ctx, productID, in) })
}

func (readOnly) PlanRevision(context.Context, string, RevisionIn) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// OpenRevision records a pushed round (§4.4 step 7): the record keeps the pull
// request's own state, the card ends DONE, the defect moves to fixing, and the
// existing FixPROpened event names the push. No new event type.
func (s *MemStore) OpenRevision(ctx context.Context, productID, taskID string, f FixPR) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.masterPtr(productID) == nil {
		return Result{}, ErrNotFound
	}
	t := s.taskByIDLocked(taskID)
	d := s.defects[f.DefectKey]
	if t == nil || t.DeskID != productID || t.Role != "fixer" || d == nil || d.ProductID != productID || d.FixTask != taskID || !isRevision(*d) {
		return Result{}, ErrNotFound
	}
	if f.State != FixPRDraft {
		f.State = FixPRReady
	}
	f.ProductID, f.TaskID, f.UpdatedAt = productID, taskID, autoFixNow()
	s.fixPRs[f.ID] = f
	d.FixPR = f.ID
	evs, err := s.resolveCardLocked(t, StatusDone, RuleRevisionPushed, RuleFixPR)
	if err != nil {
		evs = nil
	}
	evs = append(evs, s.defectEventLocked(FixPROpened, productID,
		fmt.Sprintf("revision r%d pushed to %s#%d", revisionRound(*d), f.Repo, f.Number), KindInfo,
		EventPayload{Task: d.Key, Rule: RuleFixPR, To: f.State, Reason: fmt.Sprintf("%s#%d", f.Repo, f.Number)}))
	if d.State == DefectStateTriaged {
		evs = append(evs, s.setDefectStateLocked(d, DefectStateFixing, RuleFixPR, ""))
	}
	return Result{Floor: s.floor(), NewEvents: evs, Defects: []Defect{d.Clone()}, FixPRs: []FixPR{f}}, nil
}

func (s *ArcadeStore) OpenRevision(ctx context.Context, productID, taskID string, f FixPR) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.OpenRevision(ctx, productID, taskID, f) })
}

func (readOnly) OpenRevision(context.Context, string, string, FixPR) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// reReviewKey is round k's reviewer card key (§4.5).
func reReviewKey(owner, repo string, n, k int) string {
	return owner + "/" + repo + "#" + strconv.Itoa(n) + ":" + prJobReviewer + "-r" + strconv.Itoa(k)
}

// PlanReReview plans the reviewer card of round k (§4.5): the assignment gate and
// the open-card cap apply as on pr.opened; the draft refusal does not (GAOS's own
// pull requests are drafts). The key makes it idempotent: it answers the card's id,
// planned now or already there, or "" with Skipped set.
func (s *MemStore) PlanReReview(ctx context.Context, productID, owner, repo string, n, k int) (string, Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return "", Result{}, ErrNotFound
	}
	idx := s.deskIdxByID(productID)
	if idx < 0 || !productOwns(m.Repos, owner, repo) || n <= 0 || k <= 1 {
		return "", Result{}, reject("a re-review needs an owned repository, a number and a round past the first")
	}
	// A finished card of this round is one a label asked for (D-158): it read an older commit, so the round
	// moves on. After a crash between a finished review and reviseDone that is one review too many, never one
	// too few.
	for {
		t := s.taskByDedupKeyInLocked(productID, reReviewKey(owner, repo, n, k))
		if t == nil {
			break
		}
		if t.Status != StatusDone && t.Status != StatusFailed && t.Status != StatusCanceled {
			return t.ID, Result{}, nil
		}
		k++
	}
	return s.planRoundLocked(m, idx, owner, repo, n, k, true)
}

// planRoundLocked plans the reviewer card of round k, which has none yet; capped says that the open-card cap
// applies. s.mu is held.
func (s *MemStore) planRoundLocked(m *Master, idx int, owner, repo string, n, k int, capped bool) (string, Result, error) {
	productID, key := m.ID, reReviewKey(owner, repo, n, k)
	ref := repo + "#" + strconv.Itoa(n)
	// D-135: a re-review keeps the role of the pull request's first reviewer card; none found (a
	// draft self-PR, a pruned card) plans the legacy reviewer, and the assignment gate may re-role it.
	role := roleReviewerLegacy
	if orig := s.taskByDedupKeyInLocked(productID, PREvent{Org: owner, Repo: repo, PRNumber: n}.Key(prJobReviewer)); orig != nil && isPRReviewerRole(orig.Role) {
		role = orig.Role
	}
	spec := prCardSpec{Job: prJobReviewer + "-r" + strconv.Itoa(k), Role: role, Labels: []string{LabelPRReviewAuto},
		Title: fmt.Sprintf("Review %s (round %d)", ref, k)}
	kept, skipped := gateUnassigned(*m, []prCardSpec{spec})
	if len(kept) == 0 {
		return "", Result{Skipped: skipped}, nil
	}
	if capped && s.openPRCardsLocked(productID) >= prMaxOpen() {
		return "", Result{Skipped: "cap"}, nil
	}
	ev := PREvent{Org: owner, Repo: repo, PRNumber: n}
	item := cardItem{Key: key, ID: prCardID(prWorkflowID(productID), ev, spec.Job), Title: spec.Title, Spec: spec,
		AutoDispatch: reviewerAutoStart(*m, spec.Role)}
	planned, existing, evs := s.planCardsLocked(m, s.desks[idx], []cardItem{item}, "re-review planned for "+ref)
	id := ""
	switch {
	case len(planned) > 0:
		id = planned[0]
	case len(existing) > 0:
		id = existing[0]
	}
	c := m.Clone()
	return id, Result{Master: &c, NewEvents: evs, Floor: s.floor()}, nil
}

func (s *ArcadeStore) PlanReReview(ctx context.Context, productID, owner, repo string, n, k int) (string, Result, error) {
	var id string
	_, err := s.mutate(ctx, func() (Result, error) {
		var res Result
		var err error
		id, res, err = s.proj.PlanReReview(ctx, productID, owner, repo, n, k)
		return res, err
	})
	return id, Result{}, err
}

func (readOnly) PlanReReview(context.Context, string, string, string, int, int) (string, Result, error) {
	return "", Result{}, reject(replayRefusal)
}

// ---------------------------------------------------------------- the trigger

// prTypeReviewed is Brain Town's review event (D-112 §2).
const prTypeReviewed = "pr.reviewed"

// revisionReader is the review token's reads the trigger needs. *ghClient implements it.
type revisionReader interface {
	pullRequest(ctx context.Context, owner, repo string, number int) (ghPR, error)
	pullFiles(ctx context.Context, owner, repo string, number int) ([]ghFile, error)
	selfLogin(ctx context.Context) (string, error)
	pullReviews(ctx context.Context, owner, repo string, number int) ([]ghReviewRead, error)
	reviewComments(ctx context.Context, owner, repo string, number int, id int64) ([]ghReviewComment, error)
	collaboratorPermission(ctx context.Context, owner, repo, login string) (string, error)
}

// revisionCandidate is one review the selection kept.
type revisionCandidate struct {
	Review ghReviewRead
	GAOS   bool   // written by the review token with a valid marker
	Sev    string // the marker's severity, GAOS reviews only
}

// revisionCandidates is §4.3's first pass, with no GitHub call: the reviews past
// the handled ones, in the two states that ask for change, and GAOS's own only at
// low or medium. held says a GAOS review on the head is high or critical.
func revisionCandidates(revs []ghReviewRead, self, head string, handled map[int64]bool) (out []revisionCandidate, held bool) {
	var last int64
	for id := range handled {
		if id > last {
			last = id
		}
	}
	first := len(handled) == 0
	for _, r := range revs {
		state := strings.ToUpper(r.State)
		if self != "" && strings.EqualFold(r.User.Login, self) {
			if _, sev, ok := parseReviewMarker(r.Body); ok {
				if prSeverityRank(sev) >= prSeverityRank("high") && strings.EqualFold(r.CommitID, head) {
					held = true
				}
				if r.ID <= last || handled[r.ID] || (first && !strings.EqualFold(r.CommitID, head)) {
					continue
				}
				if sev == "low" || sev == "medium" {
					out = append(out, revisionCandidate{Review: r, GAOS: true, Sev: sev})
				}
				continue
			}
		}
		if r.ID <= last || handled[r.ID] || (first && !strings.EqualFold(r.CommitID, head)) {
			continue
		}
		if state != "CHANGES_REQUESTED" && state != "COMMENTED" {
			continue
		}
		out = append(out, revisionCandidate{Review: r})
	}
	return out, held
}

// revisionFinding is an actionable review with its inline comments.
type revisionFinding struct {
	Review   ghReviewRead
	Comments []ghReviewComment
}

// renderFindings is the round's findings text (§4.3): newest first, each review
// a header, its body without markers, and its inline comments. A review whose text
// matches a secret detector is left out; its id is still answered. It answers the
// text, every id the round answers, and how many were withheld.
func renderFindings(fs []revisionFinding) (string, []int64, int) {
	sorted := append([]revisionFinding(nil), fs...)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j].Review.ID > sorted[j-1].Review.ID; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	var sb strings.Builder
	var ids []int64
	withheld := 0
	for _, f := range sorted {
		ids = append(ids, f.Review.ID)
		var one strings.Builder
		fmt.Fprintf(&one, "Review %d (%s)\n", f.Review.ID, strings.ToLower(f.Review.State))
		if b := stripMarkers(f.Review.Body); b != "" {
			one.WriteString(b + "\n")
		}
		for _, c := range f.Comments {
			fmt.Fprintf(&one, "%s:%d: %s\n", c.Path, c.Line, strings.TrimSpace(stripMarkers(c.Body)))
		}
		if screenBody(one.String()) {
			withheld++
			continue
		}
		sb.WriteString(one.String() + "\n")
	}
	return strings.TrimSpace(sb.String()), ids, withheld
}

// reviseLog logs a refusal class and lets the cursor pass.
func (f *prFlow) reviseLog(ev PREvent, class string) flowOutcome {
	f.logf("prflow: revise: %s (%s/%s#%d)", class, ev.Org, ev.Repo, ev.PRNumber)
	return flowDone
}

// reviseGHFail is the outcome of a failed GitHub read: a rate limit lets the
// cursor pass (it must not hold the one shared reader, §9 R5), a transient
// failure retries, anything else is logged and passes.
func (f *prFlow) reviseGHFail(ev PREvent, what string, err error) flowOutcome {
	var ge *ghError
	if errors.As(err, &ge) && (ge.Status == 429 || (ge.Status == 403 && ge.Retry > 0)) {
		return f.reviseLog(ev, "rate-limited")
	}
	if lookupTransient(err) {
		f.logf("prflow: revise: %s %s; retrying", what, ghErrorClass(err))
		return flowRetry
	}
	return f.reviseLog(ev, what+"-"+ghErrorClass(err))
}

// onReviewed turns a pr.reviewed event into a revision round (§4.2). It returns
// only after the round is committed, so the cursor passes the event only then.
func (f *prFlow) onReviewed(ctx context.Context, m Master, ev PREvent) flowOutcome {
	// The revision loop is GitHub's (D-114): on GitLab an approval is pr.reviewed and a
	// review comment is a note, the reverse of what D-112 assumes.
	if ev.Kind == forgeGitLab || forgeOf(ev.Org, ev.Repo) == forgeGitLab {
		return f.reviseLog(ev, "gitlab-unsupported")
	}
	if f.rv == nil || f.src == nil {
		return f.reviseLog(ev, "no-github")
	}
	repo := ev.Org + "/" + ev.Repo
	// 0. The store's own refusals, before any GitHub call.
	if why := f.st.RevisionRefusal(ctx, m.ID, repo, ev.PRNumber); why != "" {
		return f.reviseLog(ev, why)
	}
	// 1. The pull request.
	pr, err := f.rv.pullRequest(ctx, ev.Org, ev.Repo, ev.PRNumber)
	if err != nil {
		return f.reviseGHFail(ev, "pr-lookup", err)
	}
	if pr.Number == 0 {
		pr.Number = ev.PRNumber
	}
	recs, _ := f.st.FixPRs(ctx, m.ID)
	own := gaosOpened(recs, ev.Org, ev.Repo, pr)
	switch {
	case pr.Merged || !strings.EqualFold(pr.State, "open"):
		return f.reviseLog(ev, "closed")
	case pr.Head.Repo.FullName == "" || !strings.EqualFold(pr.Head.Repo.FullName, pr.Base.Repo.FullName):
		return f.reviseLog(ev, "fork")
	case pr.Draft && !own:
		return f.reviseLog(ev, "draft")
	case pr.AuthorAssociation == "" || !prAssociationOK(pr.AuthorAssociation):
		return f.reviseLog(ev, "association")
	}
	// 2. The agent author.
	if !own && !prHasLabel(pr, LabelAIAssisted) {
		return f.reviseLog(ev, "human-author")
	}
	// 3. Held: a person owns a pull request GAOS flagged.
	if f.reviewHeld(ctx, m.ID, ev) {
		return f.reviseLog(ev, "held")
	}
	// 4. The reviews.
	revs, err := f.rv.pullReviews(ctx, ev.Org, ev.Repo, ev.PRNumber)
	if err != nil {
		return f.reviseGHFail(ev, "reviews", err)
	}
	if len(revs) >= ghListMax {
		return f.reviseLog(ev, "too-many")
	}
	self, err := f.rv.selfLogin(ctx)
	if err != nil {
		return f.reviseGHFail(ev, "self", err)
	}
	handled, _ := f.st.HandledReviews(ctx, m.ID, repo, ev.PRNumber)
	cands, held := revisionCandidates(revs, self, pr.Head.SHA, handled)
	if held {
		return f.reviseLog(ev, "held")
	}
	var finds []revisionFinding
	for _, c := range cands {
		fd := revisionFinding{Review: c.Review}
		if !c.GAOS {
			perm, err := f.rv.collaboratorPermission(ctx, ev.Org, ev.Repo, c.Review.User.Login)
			if err != nil {
				return f.reviseGHFail(ev, "permission", err)
			}
			if !writePermission(perm) {
				continue
			}
		}
		comments, err := f.rv.reviewComments(ctx, ev.Org, ev.Repo, ev.PRNumber, c.Review.ID)
		if err != nil {
			return f.reviseGHFail(ev, "comments", err)
		}
		if len(comments) >= ghListMax {
			return f.reviseLog(ev, "too-many")
		}
		fd.Comments = comments
		human := !c.GAOS
		switch {
		case human && strings.EqualFold(c.Review.State, "COMMENTED") && len(comments) == 0:
			continue // a body-only comment is conversation, not a request (§4.3)
		case strings.TrimSpace(stripMarkers(c.Review.Body)) == "" && len(comments) == 0:
			continue
		}
		finds = append(finds, fd)
	}
	if len(finds) == 0 {
		return f.reviseLog(ev, "nothing-actionable")
	}
	text, ids, withheld := renderFindings(finds)
	if withheld > 0 && f.notifyPR != nil {
		f.notifyPR(ctx, m.ID, ev.PRNumber, KindReviewNeedsManual, "a review was withheld from the revision: a person reads it")
	}
	if text == "" {
		return f.reviseLog(ev, "findings-withheld")
	}
	// 5. The context at the head.
	c, landed, why := reviewFileContext(ctx, f.rv, f.src, ev.Org, ev.Repo, ev.PRNumber, pr)
	if why != "" {
		return f.reviseLog(ev, "context"+why)
	}
	// 6. Plan, in one mutation.
	res, err := f.st.PlanRevision(ctx, m.ID, RevisionIn{ReviewDefectIn: ReviewDefectIn{Repo: repo, Number: ev.PRNumber,
		Branch: pr.Head.Ref, HeadSHA: pr.Head.SHA, Files: landed, Excerpt: text, Context: c}, ReviewIDs: ids})
	switch {
	case err != nil:
		f.logf("prflow: revise: planning failed: %v", err)
		return flowDone
	case res.Skipped != "":
		return f.reviseLog(ev, strings.TrimPrefix(res.Skipped, "; "))
	case len(res.Defects) == 1:
		d := res.Defects[0]
		f.logf("prflow: revise: planned r%d (%s/%s#%d, %d review(s), card %s)", revisionRound(d), ev.Org, ev.Repo, ev.PRNumber, len(ids), d.FixTask)
	}
	return flowDone
}

// reviewHeld reports whether a reviewer card of the pull request waits for a
// person: in Review with pr-review:needs-manual (§4.2 step 3).
func (f *prFlow) reviewHeld(ctx context.Context, productID string, ev PREvent) bool {
	cards, err := f.st.PRCards(ctx, productID)
	if err != nil {
		return false
	}
	base := ev.Key(prJobReviewer)
	for _, c := range cards {
		if (c.DedupKey == base || strings.HasPrefix(c.DedupKey, base+"-r")) && heldForPerson(&c) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- the push

// ReviewPushRefused is a revision push GitHub refused while the branch stayed put.
const ReviewPushRefused = "review-push-refused"

// endRevision ends a round that will not push: the defect closes with the rule
// (so the next review event can plan a fresh round) and the card is blocked.
func (p *defectFixer) endRevision(ctx context.Context, t TaskRecord, rec FixPR, d Defect, why string) {
	_, _ = p.st.CloseReviewDefect(ctx, d.ProductID, d.Key, why)
	p.block(ctx, t, rec, why, "revision ended")
}

// failRevision is failed() for a round: GAOS's own refusals end it, and a GitHub
// error fails the card and closes the round.
func (p *defectFixer) failRevision(ctx context.Context, t TaskRecord, rec FixPR, d Defect, err error) {
	var fb *fixBlock
	if errors.As(err, &fb) {
		p.endRevision(ctx, t, rec, d, fb.Reason)
		return
	}
	class := ghErrorClass(err)
	p.logf("revise: %s failed github-%s", t.ID, class)
	_, _ = p.st.CloseReviewDefect(ctx, d.ProductID, d.Key, "github-"+class)
	_, _ = p.st.ResolvePRCard(ctx, t.DeskID, t.ID, StatusFailed, "github-"+class)
	p.closeRecord(ctx, rec)
}

// runRevision is §4.4: adopt a push a crash left behind, else check, store, and
// fast-forward the pull request's own branch; then record and finish. rec is the
// stored record of a resumed run, or the zero value.
func (p *defectFixer) runRevision(ctx context.Context, t TaskRecord, d Defect, af AutoFix, fr FixReply, rec FixPR) {
	owner, repo, ok := ghOwnerRepo(d.Repo)
	n := reviewNumber(d)
	if !ok || n <= 0 || p.gh == nil {
		p.endRevision(ctx, t, rec, d, ReviewNotTarget)
		return
	}
	branch := d.ReviewBranch
	// 1. Adopt first: a push that happened before a crash carries our trailer on
	// top of the reviewed head.
	head, found, err := p.gh.refSHA(ctx, owner, repo, branch)
	if err != nil {
		p.failRevision(ctx, t, rec, d, err)
		return
	}
	if !found {
		p.endRevision(ctx, t, rec, d, ReviewPRClosed)
		return
	}
	adopted := ""
	if !strings.EqualFold(head, d.ReviewHead) {
		cm, err := p.gh.commit(ctx, owner, repo, head)
		if err != nil {
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		if !hasTrailer(cm.Message, d.Key) || len(cm.Parents) != 1 || !strings.EqualFold(cm.Parents[0], d.ReviewHead) {
			p.endRevision(ctx, t, rec, d, ReviewBaseMoved)
			return
		}
		adopted = head
		p.logf("revise: %s adopts its earlier push %s", t.ID, shortSHA(head))
	}
	pr, err := p.gh.pullRequest(ctx, owner, repo, n)
	if err != nil {
		p.failRevision(ctx, t, rec, d, err)
		return
	}
	commit := adopted
	if adopted == "" {
		// 2. The plan, at the reviewed head.
		packet := map[string]DefectContextFile{}
		for _, f := range d.Context.Files {
			if strings.EqualFold(f.Repo, d.Repo) {
				packet[f.Path] = f
			}
		}
		plan, err := checkFix(fr, packet, af.forRepo(owner+"/"+repo), func(fp string) (ghTreeEntry, error) {
			return p.gh.treeEntry(ctx, owner, repo, d.ReviewHead, fp)
		}, fixGuard{})
		if err != nil {
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		if outside := reviewOutsidePaths(plan, d.Files); outside != "" {
			p.endRevision(ctx, t, rec, d, ReviewOutsidePaths)
			return
		}
		if screenBody(fr.Summary + "\n" + fr.Before + "\n" + fr.After) {
			p.endRevision(ctx, t, rec, d, BlockEgress)
			return
		}
		// 3. Check point 2, every time, with the write token's fresh reads.
		m, _ := configuredProduct(ctx, p.st, d.ProductID)
		why, err := checkReviewFix(ctx, p.gh, d, m)
		if err != nil {
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		if why != "" {
			p.endRevision(ctx, t, rec, d, why)
			return
		}
		// 5. CI secrets on the branch that receives the push and the base its
		// pull_request workflows filter on.
		wfs, unreadable, err := p.gh.workflows(ctx, owner, repo, d.ReviewHead)
		if err != nil {
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		if len(unreadable) > 0 {
			p.endRevision(ctx, t, rec, d, BlockCISecrets)
			return
		}
		changed := make([]string, 0, len(plan.Files))
		for _, f := range plan.Files {
			changed = append(changed, f.Path)
		}
		if _, risky := ciSecretsRisk(wfs, pr.Head.Ref, pr.Base.Ref, changed); risky {
			p.endRevision(ctx, t, rec, d, BlockCISecrets)
			return
		}
		// 6. Store, then write.
		rec = p.revisionRecord(d, t, fr, pr, rec)
		if _, err := p.st.UpsertFixPR(durably(ctx), rec); err != nil {
			p.logf("revise: the record could not be stored: %v", err)
			return
		}
		headCommit, err := p.gh.commit(ctx, owner, repo, d.ReviewHead)
		if err != nil {
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		items := make([]ghTreeItem, 0, len(plan.Files))
		for _, f := range plan.Files {
			blob, err := p.gh.createBlob(ctx, owner, repo, f.New)
			if err != nil {
				p.failRevision(ctx, t, rec, d, err)
				return
			}
			items = append(items, ghTreeItem{Path: f.Path, Mode: f.Mode, Type: "blob", SHA: blob})
		}
		tree, err := p.gh.createTree(ctx, owner, repo, headCommit.Tree, items)
		if err != nil {
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		subject := fixCommitSubject(plan, fr.Summary, fmt.Sprintf("revision r%d", revisionRound(d)))
		commit, err = p.gh.createCommit(ctx, owner, repo, fixCommitMessage(subject, d.Key), tree, d.ReviewHead)
		if err != nil {
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		if p.switchedOff(ctx, d.ProductID) { // D-151
			p.endOff(ctx, t, rec, d)
			return
		}
		own := strings.HasPrefix(branch, fixRefPrefix)
		if err := p.gh.updateRef(ctx, owner, repo, branch, commit, own); err != nil {
			if errors.Is(err, errNotFastForward) {
				if now, _, rerr := p.gh.refSHA(ctx, owner, repo, branch); rerr == nil && !strings.EqualFold(now, d.ReviewHead) {
					p.endRevision(ctx, t, rec, d, ReviewBaseMoved)
					return
				}
				p.endRevision(ctx, t, rec, d, ReviewPushRefused)
				return
			}
			p.failRevision(ctx, t, rec, d, err)
			return
		}
		p.logf("revise: %s pushed %s to %s#%d", t.ID, shortSHA(commit), d.Repo, n)
	} else if rec.ID == "" {
		rec = p.revisionRecord(d, t, fr, pr, rec)
	}
	// 7. Record.
	rec.CommitSHA, rec.Number, rec.URL = commit, n, pr.HTMLURL
	rec.Base = baseIfValid(pr.Base.Ref)
	rec.State = FixPRReady
	if pr.Draft {
		rec.State = FixPRDraft
	}
	res, err := p.st.OpenRevision(ctx, d.ProductID, t.ID, rec)
	if err != nil {
		p.logf("revise: the push could not be recorded: %v", err)
		return
	}
	if len(res.FixPRs) == 1 {
		rec = res.FixPRs[0]
	}
	// 8. The closing writes.
	p.finishRevision(ctx, rec)
}

// revisionRecord is a round's preparing record, the reply stored before any write.
func (p *defectFixer) revisionRecord(d Defect, t TaskRecord, fr FixReply, pr ghPR, rec FixPR) FixPR {
	if rec.ID != "" {
		return rec
	}
	stored, _ := json.Marshal(fr)
	now := autoFixNow()
	return FixPR{ID: fixPRID(d), ProductID: d.ProductID, DefectKey: d.Key, Repo: d.Repo, State: FixPRPreparing,
		CreatedAt: now, UpdatedAt: now, TaskID: t.ID, Difficulty: d.Difficulty, Branch: d.ReviewBranch,
		BaseSHA: d.ReviewHead, Base: baseIfValid(pr.Base.Ref), Number: reviewNumber(d), URL: pr.HTMLURL,
		Before: capBytes(stripBR53(fr.Before), 1<<10), After: capBytes(stripBR53(fr.After), 1<<10), Reply: string(stored)}
}

// postOnce posts a comment carrying a marker unless the write token already did.
func (p *defectFixer) postOnce(ctx context.Context, owner, repo string, n int, body, markerID string) error {
	if self, err := p.gh.selfLogin(ctx); err == nil && self != "" {
		if cs, err := p.gh.issueComments(ctx, owner, repo, n); err == nil {
			for _, c := range cs {
				if strings.EqualFold(c.User.Login, self) && hasRevisionMarker(c.Body, markerID) {
					return nil
				}
			}
		} else {
			return err
		}
	}
	return p.gh.addComment(ctx, owner, repo, n, body+revisionMarker(markerID))
}

// finishRevision is §4.4 step 8: the push comment, then the next review or, at
// the cap, the cap notice. Each write is idempotent; reviseDone is set last, so a
// crash or a refused re-review is tried again by resumeRevisions.
func (p *defectFixer) finishRevision(ctx context.Context, rec FixPR) {
	if rec.ReviseDone || p.gh == nil {
		return
	}
	d, err := p.st.DefectByKey(ctx, rec.ProductID, rec.DefectKey)
	if err != nil || !isRevision(d) {
		return
	}
	af, err := p.st.AutoFixOf(ctx, rec.ProductID)
	if err != nil {
		return
	}
	owner, repo, ok := ghOwnerRepo(d.Repo)
	n, k := reviewNumber(d), revisionRound(d)
	if !ok || n <= 0 || k <= 0 {
		return
	}
	limit := af.ReviseCap
	ids := strings.ReplaceAll(d.ReviseReviews, ",", ", ")
	msg := fmt.Sprintf("GAOS pushed `%s` (revision %d of %d) for review(s) %s.", shortSHA(rec.CommitSHA), k, limit, ids)
	if err := p.postOnce(ctx, owner, repo, n, msg, d.Key); err != nil {
		p.logf("revise: the push comment of %s#%d could not be posted: %s", d.Repo, n, ghErrorClass(err))
		return
	}
	if k < limit {
		id, res, err := p.st.PlanReReview(ctx, rec.ProductID, owner, repo, n, k+1)
		if err != nil || id == "" {
			p.logf("revise: the next review of %s#%d is not planned yet (%v %s)", d.Repo, n, err, res.Skipped)
			return
		}
		p.logf("revise: review r%d of %s#%d planned (%s)", k+1, d.Repo, n, id)
	} else {
		cap := fmt.Sprintf("GAOS stopped after %d revision(s) of this pull request; a person takes over.", k)
		if err := p.postOnce(ctx, owner, repo, n, cap, d.Key+":cap"); err != nil {
			p.logf("revise: the cap notice of %s#%d could not be posted: %s", d.Repo, n, ghErrorClass(err))
			return
		}
		if p.notify != nil {
			if cards, err := p.st.PRCards(ctx, rec.ProductID); err == nil {
				for _, c := range cards {
					if c.ID == rec.TaskID {
						p.notify(ctx, c, "review:medium", fmt.Sprintf("revision cap reached on %s#%d: a person takes over", d.Repo, n))
					}
				}
			}
		}
	}
	// Re-read before writing: the poller may have moved the record meanwhile (D-120 §2.4).
	if recs, err := p.st.FixPRs(ctx, rec.ProductID); err == nil {
		for _, r := range recs {
			if r.ID == rec.ID {
				rec = r
			}
		}
	}
	rec.ReviseDone, rec.UpdatedAt = true, autoFixNow()
	if _, err := p.st.UpsertFixPR(ctx, rec); err != nil {
		p.logf("revise: reviseDone could not be stored: %v", err)
	}
}

// resumeRevisions is the boot job of the closing writes (§4.8 last row): every
// recorded round whose closing writes are not done runs them again.
func (p *defectFixer) resumeRevisions(ctx context.Context) {
	f, err := p.st.Snapshot(ctx)
	if err != nil || f.Stats.Replay || p.gh == nil {
		return
	}
	for _, desk := range f.Desks {
		recs, _ := p.st.FixPRs(ctx, desk.ID)
		for _, r := range recs {
			if !isRevisionKey(r.DefectKey) || r.ReviseDone || r.State == FixPRPreparing || fixPRFinal(r.State) {
				continue
			}
			// The claim afterRun holds through runRevision → finishRevision: the two never
			// overlap now that this runs every 5 minutes (D-120 §2.4).
			if !p.claim(r.DefectKey) {
				continue
			}
			p.finishRevision(ctx, r)
			p.release(r.DefectKey)
		}
	}
}
