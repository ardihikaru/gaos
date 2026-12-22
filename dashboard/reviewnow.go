package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Review now (D-143, docs/designs/manual-pr-review.md §2): an auto-fix admin starts, by hand, the review
// of an open pull request that has no reviewer card, for example one that arrived while the AI manager
// was off. It plans through the same flow as a delivery and starts through the board's own dispatch, so
// no gate is skipped.

const (
	reviewNowPerMinute = 10
	reviewNowDeadline  = 90 * time.Second

	reviewNotAdmin = "Only an auto-fix admin can start a review."
	reviewAIOff    = "AI manager is off."
)

// reviewRefusal is a review that did not start, as the operator reads it.
type reviewRefusal struct {
	Status int
	Msg    string
}

// ---------------------------------------------------------------- the control

// ReviewAction is what a pull request's row offers. At most one of CardHref, Waiting and Label is set.
type ReviewAction struct {
	CardHref string // the reviewer card that exists already
	Waiting  bool   // the card cap refused it; GAOS plans it once there is room
	Button   bool
	Off      string // why the button is disabled; "" when it is not
	AIOff    bool   // Off is the switch: link to Integrations
	PostURL  string
	Ref      string
	Key      string // the row's PullRequest.Key: app.js gives focus back to that row
	View     string // the page the form is on: "notifications" or "prs"
	ID       string // the id fragment that ties the reason to the button
}

// reviewDesk answers which action a pull request offers, reading each product's rows and cards once.
type reviewDesk struct {
	s            *server
	ctx          context.Context
	masters      []Master
	replay       bool
	admin, aiOn  bool
	rows         map[string][]PullRequest
	reviewerCard map[string]map[string]string // product -> lower-cased dedup key -> card id
}

func (s *server) newReviewDesk(r *http.Request, admin bool) *reviewDesk {
	d := &reviewDesk{s: s, ctx: r.Context(), admin: admin,
		rows: map[string][]PullRequest{}, reviewerCard: map[string]map[string]string{}}
	_, d.replay = s.mut(r).(readOnly)
	d.masters, _ = s.store.Masters(d.ctx)
	if sw, err := s.store.AISwitch(d.ctx); err == nil {
		d.aiOn = sw.On
	}
	return d
}

// firstLister is the product that receives a repository's events: the first that lists it.
func firstLister(ms []Master, owner, repo string) string {
	for _, m := range ms {
		if productOwns(m.Repos, owner, repo) {
			return m.ID
		}
	}
	return ""
}

func reviewerKey(owner, repo string, n int) string {
	return PREvent{Org: owner, Repo: repo, PRNumber: n}.Key(prJobReviewer)
}

func (d *reviewDesk) card(productID, key string) string {
	m, ok := d.reviewerCard[productID]
	if !ok {
		m = map[string]string{}
		cards, _ := d.s.store.PRCards(d.ctx, productID)
		for _, c := range cards {
			m[strings.ToLower(c.DedupKey)] = c.ID
		}
		d.reviewerCard[productID] = m
	}
	return m[strings.ToLower(key)]
}

// row is a product's review row of owner/repo#n.
func (d *reviewDesk) row(productID, owner, repo string, n int) (PullRequest, bool) {
	rows, ok := d.rows[productID]
	if !ok {
		rows, _ = d.s.store.PullRequests(d.ctx, productID)
		d.rows[productID] = rows
	}
	return reviewRow(rows, owner, repo, n)
}

func reviewRow(rows []PullRequest, owner, repo string, n int) (PullRequest, bool) {
	for _, r := range rows {
		if r.Kind == PRKindReview && r.Number == n && strings.EqualFold(r.Repo, owner+"/"+repo) {
			return r, true
		}
	}
	return PullRequest{}, false
}

// action is the first line of the design's §2.1 table that holds, or nil for no control.
func (d *reviewDesk) action(productID string, row PullRequest, view, id string) *ReviewAction {
	owner, repo, ok := ghOwnerRepo(row.Repo)
	if !ok || row.Kind != PRKindReview || row.State != PRStateOpen || firstLister(d.masters, owner, repo) != productID {
		return nil
	}
	if c := d.card(productID, reviewerKey(owner, repo, row.Number)); c != "" {
		return &ReviewAction{CardHref: "c/" + url.PathEscape(c)}
	}
	if row.CapSkippedAt > 0 {
		return &ReviewAction{Waiting: true}
	}
	if d.replay {
		return nil
	}
	a := &ReviewAction{Button: true, View: view, ID: id, Ref: aiPRRef(row.Repo, row.Number), Key: row.Key,
		PostURL: "products/" + url.PathEscape(productID) + "/prs/review"}
	switch {
	case !d.admin:
		a.Off = reviewNotAdmin
	case !d.aiOn:
		a.Off, a.AIOff = reviewAIOff, true
	}
	return a
}

// notice is the action of a dropped review's notice, nil for every other notice.
func (d *reviewDesk) notice(n Notice) *ReviewAction {
	if !aiDropIsReview(n) {
		return nil
	}
	owner, repo, num, ok := parsePRRef(n.Ref)
	if !ok {
		return nil
	}
	row, ok := d.row(n.ProductID, owner, repo, num)
	if !ok {
		return nil
	}
	return d.action(n.ProductID, row, "notifications", "rv-"+strconv.Itoa(n.Seq))
}

// ---------------------------------------------------------------- the route

// handleReviewNow is POST /products/{id}/prs/review (form fields ref and view). Every refusal up to
// takeReview is answered without reading the forge.
func (s *server) handleReviewNow(w http.ResponseWriter, r *http.Request) {
	ss, ok := sessionOf(r)
	if !ok || ss.Email == "" {
		writeBoardJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to the back office"})
		return
	}
	if !autoFixAdmin(ss.Email) {
		s.retargetFail(w, r, http.StatusForbidden, "Only accounts on the auto-fix admin list can start a review.")
		return
	}
	if _, replay := s.mut(r).(readOnly); replay {
		s.retargetFail(w, r, http.StatusConflict, "This view is a replay; nothing is written.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		s.retargetFail(w, r, http.StatusBadRequest, "The form could not be read.")
		return
	}
	id, view := r.PathValue("id"), r.PostFormValue("view")
	d := s.newReviewDesk(r, true)
	owner, repo, n, refOK := parsePRRef(r.PostFormValue("ref"))
	row, found := PullRequest{}, false
	if refOK {
		row, found = d.row(id, owner, repo, n)
	}
	if no := s.reviewPrechecks(d, id, row, found); no != nil {
		s.retargetFail(w, r, no.Status, no.Msg)
		return
	}
	key := strings.ToLower(aiPRRef(row.Repo, row.Number))
	if no := s.flow.takeReview(key, time.Now()); no != nil {
		s.retargetFail(w, r, no.Status, no.Msg)
		return
	}
	defer s.flow.releaseReview(key)
	// A closed tab must not cut a write in half.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), reviewNowDeadline)
	defer cancel()
	ref := aiPRRef(row.Repo, row.Number)
	toast, no := s.flow.reviewNow(ctx, id, row, ss.Email)
	if no != nil {
		s.flow.logf("prflow: review now of %s by %s: refused (%d)", ref, actorHandle(ss.Email), no.Status)
		s.retargetFail(w, r, no.Status, no.Msg)
		return
	}
	s.flow.logf("prflow: review now of %s by %s: %s", ref, actorHandle(ss.Email), toast.outcome)
	if view == "prs" { // the list and an open drawer re-read themselves, as after a Re-sync
		v, _ := s.newView(r)
		v.Toast = toast.text
		w.Header().Set("HX-Trigger", "prs-changed")
		s.rend.RenderWithChrome(w, "empty", v)
		return
	}
	s.renderBOView(w, r, Result{Toast: toast.text}, "notifications")
}

func (s *server) reviewPrechecks(d *reviewDesk, id string, row PullRequest, found bool) *reviewRefusal {
	if !found {
		return &reviewRefusal{http.StatusNotFound, "No such pull request."}
	}
	owner, repo, _ := ghOwnerRepo(row.Repo)
	owns := false
	for _, m := range d.masters {
		owns = owns || (m.ID == id && productOwns(m.Repos, owner, repo))
	}
	switch {
	case !owns:
		return &reviewRefusal{http.StatusUnprocessableEntity, "GAOS no longer follows this repository for this product."}
	case firstLister(d.masters, owner, repo) != id:
		return &reviewRefusal{http.StatusConflict, "Another product receives this repository's events; start the review there."}
	case d.card(id, reviewerKey(owner, repo, row.Number)) != "":
		return &reviewRefusal{http.StatusConflict, "This pull request already has a review card."}
	case !d.aiOn:
		return &reviewRefusal{http.StatusConflict, "AI manager is off. Switch it on in Integrations first."}
	case !runnerMaySpend():
		return &reviewRefusal{http.StatusConflict, "The runner is off (GAOS_RUNNER); no review can start."}
	case s.flow == nil || !forgeHas(s.flow.gh, row.Repo):
		return &reviewRefusal{http.StatusUnprocessableEntity, "Reading pull requests from this repository's forge is not configured."}
	}
	return nil
}

// takeReview claims a pull request for one start and counts it against the instance's rate. A busy
// refusal spends nothing.
func (f *prFlow) takeReview(key string, now time.Time) *reviewRefusal {
	f.reviewMu.Lock()
	defer f.reviewMu.Unlock()
	if f.reviewBusy[key] {
		return &reviewRefusal{http.StatusConflict, "GAOS is already starting this review."}
	}
	keep := f.reviewStarts[:0]
	for _, t := range f.reviewStarts {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	f.reviewStarts = keep
	if len(keep) >= reviewNowPerMinute {
		return &reviewRefusal{http.StatusTooManyRequests, "Too many reviews started in the last minute. Try again in a minute."}
	}
	f.reviewStarts = append(f.reviewStarts, now)
	if f.reviewBusy == nil {
		f.reviewBusy = map[string]bool{}
	}
	f.reviewBusy[key] = true
	return nil
}

func (f *prFlow) releaseReview(key string) {
	f.reviewMu.Lock()
	defer f.reviewMu.Unlock()
	delete(f.reviewBusy, key)
}

// ---------------------------------------------------------------- the plan and the start

const forgeUnreadable = "The forge could not be read; try again in a minute."

// reviewSkips says why GAOS does not review a pull request, by the gate of prepare that refused it.
var reviewSkips = map[string]string{
	"draft":    "it is a draft",
	"fork":     "it comes from a fork",
	"stranger": "its author is not a member of the repository",
}

// reviewToast is a request that was recorded: the text the operator reads and the word the log keeps.
type reviewToast struct{ text, outcome string }

// reviewNow plans the review of one open pull request as a delivery would, then starts its card.
func (f *prFlow) reviewNow(ctx context.Context, productID string, row PullRequest, actor string) (reviewToast, *reviewRefusal) {
	owner, repo, _ := ghOwnerRepo(row.Repo)
	pr, skip, err := f.prepare(ctx, owner, repo, row.Number)
	switch {
	case err != nil && lookupTransient(err):
		return reviewToast{}, &reviewRefusal{http.StatusFailedDependency, forgeUnreadable}
	case err != nil:
		return reviewToast{}, &reviewRefusal{http.StatusUnprocessableEntity,
			"The forge refused to show this pull request; check GAOS's access to the repository."}
	case pr.Merged || !strings.EqualFold(pr.State, "open"):
		return reviewToast{}, &reviewRefusal{http.StatusConflict, "This pull request is no longer open."}
	case skip != "":
		return reviewToast{}, &reviewRefusal{http.StatusUnprocessableEntity,
			"GAOS does not review this pull request: " + reviewSkips[skip] + "."}
	}
	out := f.handle(ctx, PREvent{Kind: "github", Type: prTypeOpened, Org: owner, Repo: repo, PRNumber: row.Number, Title: pr.Title})
	card, ok := f.reviewCard(ctx, productID, reviewerKey(owner, repo, row.Number))
	if !ok {
		return f.whyNoReview(ctx, productID, row, out)
	}
	return f.startReview(ctx, productID, card.ID, aiPRRef(row.Repo, row.Number), actor), nil
}

func (f *prFlow) reviewCard(ctx context.Context, productID, key string) (TaskRecord, bool) {
	cards, _ := f.st.PRCards(ctx, productID)
	for _, c := range cards {
		if strings.EqualFold(c.DedupKey, key) {
			return c, true
		}
	}
	return TaskRecord{}, false
}

// whyNoReview names why the flow planned no reviewer card.
func (f *prFlow) whyNoReview(ctx context.Context, productID string, row PullRequest, out flowOutcome) (reviewToast, *reviewRefusal) {
	if out == flowRetry {
		return reviewToast{}, &reviewRefusal{http.StatusFailedDependency, forgeUnreadable}
	}
	owner, repo, _ := ghOwnerRepo(row.Repo)
	rows, _ := f.st.PullRequests(ctx, productID)
	if now, ok := reviewRow(rows, owner, repo, row.Number); ok && now.CapSkippedAt > 0 {
		return reviewToast{"The card cap is full. The review is planned when there is room.", "waits for room"}, nil
	}
	if m, err := f.st.Master(ctx, productID); err == nil {
		runs := false
		for _, r := range reviewerRoles {
			runs = runs || roleRuns(m, r)
		}
		if !runs {
			return reviewToast{}, &reviewRefusal{http.StatusUnprocessableEntity, "No reviewer agent is assigned to this product."}
		}
	}
	if !f.st.AIFlag().Load() {
		return reviewToast{}, &reviewRefusal{http.StatusConflict, "AI manager is off. Switch it on in Integrations first."}
	}
	return reviewToast{}, &reviewRefusal{http.StatusConflict,
		"GAOS planned no review: the pull request changes only QA files, or its state changed meanwhile."}
}

// startReview starts a planned reviewer card through the board's own dispatch. The scheduler or a
// second person may be first, and a refused packet leaves the card BLOCKED, so the card's status
// afterwards, not the error, says what happened.
func (f *prFlow) startReview(ctx context.Context, productID, taskID, ref, actor string) reviewToast {
	status := func() string {
		cards, _ := f.st.PRCards(ctx, productID)
		for _, c := range cards {
			if c.ID == taskID {
				return c.Status
			}
		}
		return ""
	}
	_, err := f.st.ReadyReviewCard(ctx, productID, taskID, actor)
	if err == nil && status() == StatusReady {
		if _, err = f.st.MoveCard(ctx, productID, taskID, CardMove{Column: ColWorking, Actor: actor}); err == nil {
			return reviewToast{"Review of " + ref + " started.", "started"}
		}
	}
	why := "its state could not be recorded; check the board"
	switch {
	case errors.Is(err, ErrRejected):
		why = strings.TrimRight(strings.TrimSpace(err.Error()), ".")
	case err != nil:
		f.logf("prflow: review now: %s could not be started: %T", taskID, err)
	default:
		why = "it was not dispatched"
	}
	switch st := status(); st {
	case StatusPending, StatusReady:
		return reviewToast{"Review of " + ref + " is planned but has not started: " + why + ". Start it from the board.", "planned, not started"}
	case StatusBlocked:
		return reviewToast{"Review of " + ref + " is blocked: " + why + ". Unblock it on the board.", "blocked"}
	case "", StatusCanceled, StatusFailed:
		return reviewToast{"Review of " + ref + " did not start: " + why + ". Check the board.", "not started"}
	}
	return reviewToast{"Review of " + ref + " started.", "started"}
}

// ReadyReviewCard readies a planned reviewer card of a pull request on a person's request (D-143): the
// hop the board leaves to the scheduler, which may have made it already. A card in any other status is
// left as it is.
func (s *MemStore) ReadyReviewCard(ctx context.Context, productID, taskID, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.taskPtr(taskID)
	if t == nil || t.DeskID != productID || !isPRReviewerRole(t.Role) {
		return Result{}, ErrNotFound
	}
	if _, _, _, ok := prKeyParts(t.DedupKey); !ok {
		return Result{}, ErrNotFound
	}
	if t.Status != StatusPending {
		return s.result(""), nil
	}
	e, ok := s.moveTaskWithLocked(taskID, StatusReady, MoveSchedule, EventPayload{Actor: actorAlias(actor)})
	if !ok {
		return Result{}, reject("the card could not be made ready")
	}
	return s.result("", e), nil
}

func (s *ArcadeStore) ReadyReviewCard(ctx context.Context, productID, taskID, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.ReadyReviewCard(ctx, productID, taskID, actor) })
}

func (readOnly) ReadyReviewCard(context.Context, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
