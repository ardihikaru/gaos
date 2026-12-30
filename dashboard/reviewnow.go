package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Review now (D-143, docs/designs/manual-pr-review.md §2): a signed-in account that may write (D-184,
// no longer only an auto-fix admin) starts, by hand, the review
// of an open pull request that has no reviewer card, for example one that arrived while the AI manager
// was off. It plans through the same flow as a delivery and starts through the board's own dispatch, so
// no gate is skipped.

const (
	reviewNowPerMinute = 10
	reviewNowDeadline  = 90 * time.Second

	// reviewReadOnly is why a read-only account sees the button disabled (D-184).
	reviewReadOnly = "This account is read-only; it cannot start a review."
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
	s       *server
	ctx     context.Context
	masters []Master
	replay  bool
	// may says the viewer may start a review (D-184); aiOn is the AI manager switch.
	may, aiOn bool
	rows      map[string][]PullRequest
	outcomes  map[string]map[string]reviewOutcome // product -> prRefKey
}

// mayStartReview reports whether the request's session may start a review by hand: any signed-in
// account that is not read-only (D-184).
func mayStartReview(r *http.Request) bool {
	// The session carries the signed-in address and its read-only mark.
	ss, ok := sessionOf(r)
	// No session, no address or a read-only account starts nothing.
	return ok && ss.Email != "" && !ss.ReadOnly
}

// newReviewDesk is the desk of one request, for the viewer who sent it.
func (s *server) newReviewDesk(r *http.Request) *reviewDesk {
	// A replay view writes nothing, so it offers no start.
	_, replay := s.mut(r).(readOnly)
	// The viewer's right is read from the session, not passed in.
	return s.newReviewDeskAt(r.Context(), mayStartReview(r), replay)
}

func (s *server) newReviewDeskAt(ctx context.Context, may, replay bool) *reviewDesk {
	d := &reviewDesk{s: s, ctx: ctx, may: may, replay: replay,
		rows: map[string][]PullRequest{}, outcomes: map[string]map[string]reviewOutcome{}}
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

// review is what became of repo#n's agent review.
func (d *reviewDesk) review(productID, repo string, n int) reviewOutcome {
	m, ok := d.outcomes[productID]
	if !ok {
		cards, _ := d.s.store.PRCards(d.ctx, productID)
		m = outcomesOf(cards)
		d.outcomes[productID] = m
	}
	return m[prRefKey(repo, n)]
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

// action is the first line that holds of manual-pr-review.md §2.1 and, for a pull request that has a
// reviewer card, of pr-review-filter.md §5.1; nil for no control. A notice links to the card instead.
func (d *reviewDesk) action(productID string, row PullRequest, view, id string) *ReviewAction {
	owner, repo, ok := ghOwnerRepo(row.Repo)
	if !ok || row.Kind != PRKindReview || row.State != PRStateOpen || firstLister(d.masters, owner, repo) != productID {
		return nil
	}
	o := d.review(productID, row.Repo, row.Number)
	if o.Latest != nil && view == "notifications" {
		return &ReviewAction{CardHref: "c/" + url.PathEscape(o.Latest.ID)}
	}
	if o.Latest == nil && row.CapSkippedAt > 0 {
		return &ReviewAction{Waiting: true}
	}
	if d.replay {
		return nil
	}
	a := &ReviewAction{Button: true, View: view, ID: id, Ref: aiPRRef(row.Repo, row.Number), Key: row.Key,
		PostURL: "products/" + url.PathEscape(productID) + "/prs/review"}
	if o.startRefusal() != "" {
		return nil
	}
	switch {
	// A read-only account sees why it cannot start one.
	case !d.may:
		a.Off = reviewReadOnly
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

// reviewStarter is the account that may start a review by hand, once the request's form is read. It
// answers every refusal itself.
func (s *server) reviewStarter(w http.ResponseWriter, r *http.Request) (string, bool) {
	ss, ok := sessionOf(r)
	if !ok || ss.Email == "" {
		writeBoardJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to the back office"})
		return "", false
	}
	// D-184: any writing account may start a review; the gate refuses a read-only POST already, and this
	// keeps the rule true if the route is ever exempted there.
	if ss.ReadOnly {
		s.retargetFail(w, r, http.StatusForbidden, reviewReadOnly)
		return "", false
	}
	if _, replay := s.mut(r).(readOnly); replay {
		s.retargetFail(w, r, http.StatusConflict, "This view is a replay; nothing is written.")
		return "", false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		s.retargetFail(w, r, http.StatusBadRequest, "The form could not be read.")
		return "", false
	}
	return ss.Email, true
}

// handleReviewNow is POST /products/{id}/prs/review (form fields ref and view). Every refusal up to
// takeReview is answered without reading the forge.
func (s *server) handleReviewNow(w http.ResponseWriter, r *http.Request) {
	email, ok := s.reviewStarter(w, r)
	if !ok {
		return
	}
	id, view := r.PathValue("id"), r.PostFormValue("view")
	d := s.newReviewDesk(r)
	owner, repo, n, refOK := parsePRRef(r.PostFormValue("ref"))
	row, found := PullRequest{}, false
	if refOK {
		row, found = d.row(id, owner, repo, n)
	}
	if no := s.reviewPrechecks(d, id, row, found); no != nil {
		s.retargetFail(w, r, no.Status, no.Msg)
		return
	}
	s.startReviewOf(w, r, id, view, row, email, false)
}

// startOwnReview starts the AI review of a pull request GAOS opened itself (D-156), without waiting for the
// forge's event. A review that exists already, or waits for room, is as good as started; an error is the
// reason the operator reads.
func (s *server) startOwnReview(ctx context.Context, productID, repo string, n int, actor string) error {
	if s.flow == nil {
		return errors.New("Reading pull requests is not configured.")
	}
	owner, name := splitRepo(repo)
	d := s.newReviewDeskAt(ctx, true, false)
	o := d.review(productID, repo, n)
	if o.reviewed() {
		return nil
	}
	if o.Latest != nil {
		switch o.Latest.Status {
		case StatusDispatched, StatusRunning, StatusReview, StatusAwaitingInput, StatusDone:
			return nil
		case StatusCanceled: // only a person's Review now reopens it (D-174)
			return errors.New(reviewCanceled)
		}
	}
	row, found := d.row(productID, owner, name, n)
	if !found {
		row = PullRequest{Repo: repo, Number: n, Kind: PRKindReview, State: PRStateOpen}
	}
	if no := s.reviewPrechecks(d, productID, row, true); no != nil {
		return errors.New(no.Msg)
	}
	key := strings.ToLower(aiPRRef(repo, n))
	if no := s.flow.takeReview(key, time.Now()); no != nil {
		return errors.New(no.Msg)
	}
	defer s.flow.releaseReview(key)
	if !found {
		var no *reviewRefusal
		if row, no = s.flow.canonicalRow(ctx, row); no != nil {
			return errors.New(no.Msg)
		}
	}
	toast, no := s.flow.reviewNow(ctx, productID, row, actor)
	if no != nil {
		return errors.New(no.Msg)
	}
	s.flow.logf("prflow: own review of %s: %s", aiPRRef(repo, n), toast.outcome)
	switch toast.outcome {
	case "started", "already posted", "waits for room", "planned, not started":
		return nil
	}
	return errors.New(toast.text)
}

// startReviewOf claims one pull request, starts its review and answers the operator. canonical makes the
// row carry the forge's own spelling of the repository first: a card's key is compared exactly, so a
// reference typed in another letter case would plan a second card beside the one an event plans (D-148).
func (s *server) startReviewOf(w http.ResponseWriter, r *http.Request, id, view string, row PullRequest, email string, canonical bool) {
	key := strings.ToLower(aiPRRef(row.Repo, row.Number))
	if no := s.flow.takeReview(key, time.Now()); no != nil {
		s.retargetFail(w, r, no.Status, no.Msg)
		return
	}
	defer s.flow.releaseReview(key)
	// A closed tab must not cut a write in half.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), reviewNowDeadline)
	defer cancel()
	if canonical {
		var no *reviewRefusal
		if row, no = s.flow.canonicalRow(ctx, row); no != nil {
			s.retargetFail(w, r, no.Status, no.Msg)
			return
		}
	}
	ref := aiPRRef(row.Repo, row.Number)
	toast, no := s.flow.reviewNow(ctx, id, row, email)
	if no != nil {
		s.flow.logf("prflow: review now of %s by %s: refused (%d)", ref, actorHandle(email), no.Status)
		s.retargetFail(w, r, no.Status, no.Msg)
		return
	}
	s.flow.logf("prflow: review now of %s by %s: %s", ref, actorHandle(email), toast.outcome)
	if view == "prs" { // the list and an open drawer re-read themselves, as after a Re-sync
		v, _ := s.newView(r)
		v.Toast = toast.text
		w.Header().Set("HX-Trigger", "prs-changed")
		s.rend.RenderWithChrome(w, "empty", v)
		return
	}
	if view == "board" { // D-171: the columns that changed
		s.renderBoardAfter(w, r, Result{Toast: toast.text}, id)
		return
	}
	s.renderBOView(w, r, Result{Toast: toast.text}, "notifications")
}

// ---------------------------------------------------------------- by reference (D-148)

const (
	reviewRefMax = 300
	reviewRefBad = "Paste a pull request link, or owner/repo#number."
)

// prLinkTailRe is what a browser's address adds after a pull request's number on one of its tabs.
var prLinkTailRe = regexp.MustCompile(`^(https://.*/(?:pull|merge_requests)/\d+)/(?:files|commits|changes|checks|diffs|pipelines)(?:/[^\s]*)?$`)

// parsePRLink reads owner/repo#n, or a pull request's page on a forge GAOS knows, whichever of its tabs
// was open. The link is only read: nothing ever fetches it.
func parsePRLink(raw string) (owner, repo string, n int, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > reviewRefMax {
		return "", "", 0, false
	}
	if !strings.Contains(raw, "://") {
		if owner, repo, n, ok = parsePRRef(raw); ok && repoOK(owner+"/"+repo) {
			return owner, repo, n, true
		}
		return "", "", 0, false
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimRight(raw, "/")
	if m := prLinkTailRe.FindStringSubmatch(raw); m != nil {
		raw = m[1]
	}
	return parseGitHubPRURL(raw)
}

// handleReviewByRef is POST /prs/review (form field ref): Review now for a pull request GAOS has no row
// of, because its event never arrived. The product is the one that receives the repository's events.
func (s *server) handleReviewByRef(w http.ResponseWriter, r *http.Request) {
	email, ok := s.reviewStarter(w, r)
	if !ok {
		return
	}
	owner, repo, n, ok := parsePRLink(r.PostFormValue("ref"))
	if !ok {
		s.retargetFail(w, r, http.StatusBadRequest, reviewRefBad)
		return
	}
	d := s.newReviewDesk(r)
	id := firstLister(d.masters, owner, repo)
	if id == "" {
		s.retargetFail(w, r, http.StatusNotFound, "No product in GAOS follows this repository.")
		return
	}
	row, found := d.row(id, owner, repo, n)
	if !found {
		row = PullRequest{Repo: owner + "/" + repo, Number: n, Kind: PRKindReview, State: PRStateOpen}
	}
	if no := s.reviewPrechecks(d, id, row, true); no != nil {
		s.retargetFail(w, r, no.Status, no.Msg)
		return
	}
	s.startReviewOf(w, r, id, "prs", row, email, !found)
}

// canonicalRow gives a row the forge's own spelling of its repository. A pull request that cannot be
// read keeps the row: reviewNow reads it again and says why.
func (f *prFlow) canonicalRow(ctx context.Context, row PullRequest) (PullRequest, *reviewRefusal) {
	owner, repo, _ := ghOwnerRepo(row.Repo)
	pr, _, err := f.prepare(ctx, owner, repo, row.Number)
	name := pr.Base.Repo.FullName
	if err != nil || name == "" || !repoOK(name) {
		return row, nil
	}
	if !strings.EqualFold(name, row.Repo) {
		return row, &reviewRefusal{http.StatusConflict, "This repository is now called " + name + "; use that."}
	}
	row.Repo = name
	return row, nil
}

// PRLookup is the form that starts a review by reference; nil for an account that may not use it.
type PRLookup struct {
	Off   string // why it is disabled; "" when it is not
	AIOff bool
}

func (d *reviewDesk) lookup() *PRLookup {
	switch {
	// The form is hidden from a viewer who may not start, and in a replay.
	case !d.may || d.replay:
		return nil
	case !d.aiOn:
		return &PRLookup{Off: reviewAIOff, AIOff: true}
	}
	return &PRLookup{}
}

func (s *server) reviewPrechecks(d *reviewDesk, id string, row PullRequest, found bool) *reviewRefusal {
	if !found {
		return &reviewRefusal{http.StatusNotFound, "No such pull request."}
	}
	owner, repo, _ := ghOwnerRepo(row.Repo)
	owns, busy := false, d.review(id, row.Repo, row.Number).startRefusal()
	for _, m := range d.masters {
		owns = owns || (m.ID == id && productOwns(m.Repos, owner, repo))
	}
	switch {
	case !owns:
		return &reviewRefusal{http.StatusUnprocessableEntity, "GAOS no longer follows this repository for this product."}
	case firstLister(d.masters, owner, repo) != id:
		return &reviewRefusal{http.StatusConflict, "Another product receives this repository's events; start the review there."}
	case busy != "":
		return &reviewRefusal{http.StatusConflict, busy}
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

const catalogUnreadable = "The coding policy catalog could not be read; the review waits for it. Try again in a minute."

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
	if card, ok := f.latestReviewCard(ctx, productID, row); ok {
		toast, no := f.restartReview(ctx, productID, row, card, pr, actor)
		f.labelRestarted(ctx, productID, row, card, pr, toast)
		return toast, no
	}
	out := f.handle(ctx, PREvent{Kind: "github", Type: prTypeOpened, Org: owner, Repo: repo, PRNumber: row.Number, Title: pr.Title, Asked: true})
	card, ok := f.reviewCard(ctx, productID, reviewerKey(owner, repo, row.Number))
	if !ok {
		return f.whyNoReview(ctx, productID, row, out)
	}
	return f.startReview(ctx, productID, card.ID, aiPRRef(row.Repo, row.Number), actor), nil
}

// labelRestarted labels a pull request whose first review was just started from a card that existed, when
// GitHub shows it without the label (D-171). A person asked for this review, so a label somebody took off
// is put back; the poll never does that.
func (f *prFlow) labelRestarted(ctx context.Context, productID string, row PullRequest, card TaskRecord, pr ghPR, toast reviewToast) {
	if toast.outcome != "started" && toast.outcome != "planned, not started" {
		return
	}
	if round, _ := reviewRound(&card); round != 1 || containsFold(prAILabels(pr), LabelAIInitialReview) {
		return
	}
	owner, repo, _ := ghOwnerRepo(row.Repo)
	f.logf("prflow: review now of %s: %s was missing and is added", aiPRRef(row.Repo, row.Number), LabelAIInitialReview)
	f.labels.add(ctx, productID, owner, repo, row.Number, LabelAIInitialReview)
}

func (f *prFlow) latestReviewCard(ctx context.Context, productID string, row PullRequest) (TaskRecord, bool) {
	cards, _ := f.st.PRCards(ctx, productID)
	if o := outcomesOf(cards)[prRefKey(row.Repo, row.Number)]; o.Latest != nil {
		return *o.Latest, true
	}
	return TaskRecord{}, false
}

// restartReview starts the review of a pull request that has a card already: one that failed, is blocked, was canceled
// or never started (docs/designs/pr-review-filter.md §5.2). pr was read from the forge just now.
func (f *prFlow) restartReview(ctx context.Context, productID string, row PullRequest, card TaskRecord, pr ghPR, actor string) (reviewToast, *reviewRefusal) {
	owner, repo, _ := ghOwnerRepo(row.Repo)
	ref := aiPRRef(row.Repo, row.Number)
	unreadable := &reviewRefusal{http.StatusFailedDependency, forgeUnreadable}
	// These two classes of a failed post may have reached the forge. Another turn would be paid for and
	// its review dropped, so look first.
	lookFirst := card.Status == StatusFailed && (card.BlockReason == "github-transport" || card.BlockReason == "github-error")
	if card.Status == StatusCanceled { // D-174: a cancel in Review may have met a post under way, and left no reason
		if f.posting != nil && f.posting(card.ID) {
			return reviewToast{}, &reviewRefusal{http.StatusConflict, "GAOS is still finishing this review. Try again in a minute."}
		}
		p, err := f.st.AIProgress(ctx, productID, card.ID)
		lookFirst = err != nil || p.Attempt > 0
	}
	if lookFirst {
		if f.landed == nil {
			return reviewToast{}, unreadable
		}
		found, err := f.landed(ctx, owner, repo, row.Number, card.ID)
		if err != nil {
			return reviewToast{}, unreadable
		}
		if found {
			if _, err := f.st.HoldReview(ctx, productID, card.ID, reasonReviewPosted+" (found on the forge)"); err != nil {
				f.logf("prflow: review now: %s could not be recorded as posted: %T", card.ID, err)
			}
			f.tellBlockStays(ctx, productID, row, card)
			return reviewToast{"The review of " + ref + " was already posted.", "already posted"}, nil
		}
	}
	// A failed or blocked card gets the diff of today's head. One that is waiting keeps the diff it has: the
	// scheduler may be starting it, and its review is pinned to the head in the cache.
	_, cached := f.ctx.get(card.DedupKey)
	if card.Status == StatusFailed || card.Status == StatusBlocked || card.Status == StatusCanceled || !cached {
		pc, ok := f.readContext(ctx, card.DedupKey, owner, repo, row.Number, pr, card.Role)
		if !ok && f.waitsForPolicy(ctx, owner, repo, policyDownFor) {
			return reviewToast{}, &reviewRefusal{http.StatusFailedDependency, catalogUnreadable}
		}
		if !ok {
			return reviewToast{}, unreadable
		}
		if now, ok := f.latestReviewCard(ctx, productID, row); ok && now.ID == card.ID && now.Status == card.Status {
			f.ctx.put(card.DedupKey, pc)
		}
	}
	return f.startReview(ctx, productID, card.ID, ref, actor), nil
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
	m, merr := f.st.Master(ctx, productID)
	now, ok := reviewRow(rows, owner, repo, row.Number)
	off := merr == nil && (reviewOffFor(m, owner, repo) || (ok && now.SizeClass == prHuge)) // D-165, D-168
	if ok && now.CapSkippedAt > 0 && !off {
		return reviewToast{"The card cap is full. The review is planned when there is room.", "waits for room"}, nil
	}
	if merr == nil {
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
	if open, err := f.st.OpenPRCards(ctx, productID); off && err == nil && open >= prMaxOpen() {
		return reviewToast{}, &reviewRefusal{http.StatusConflict, reviewCapFull} // D-165: nothing waits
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
	if errors.Is(err, ErrRejected) {
		return reviewToast{"Review of " + ref + " did not start: " + err.Error(), "refused"}
	}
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

// ReadyReviewCard readies a pull request's latest reviewer card on a person's request (D-143): a planned
// one, which is the hop the board leaves to the scheduler, or one that failed, is blocked or was canceled (D-174). It asks
// startRefusal again under the lock, because a label or another review may have come since the click. A
// card that is ready or was started meanwhile is left as it is.
func (s *MemStore) ReadyReviewCard(ctx context.Context, productID, taskID, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.taskPtr(taskID)
	if t == nil || t.DeskID != productID || !isPRReviewerRole(t.Role) {
		return Result{}, ErrNotFound
	}
	ref := prCardRef(t)
	if ref == "" {
		return Result{}, ErrNotFound
	}
	if t.Status == StatusDispatched || t.Status == StatusRunning {
		return s.result(""), nil
	}
	var cards []*TaskRecord
	for i := range s.tasks {
		if o := &s.tasks[i]; o.DeskID == productID && isPRReviewerRole(o.Role) && prCardRef(o) == ref {
			cards = append(cards, o)
		}
	}
	o := reviewOutcomeOf(cards)
	if no := o.startRefusal(); no != "" {
		return Result{}, reject(no)
	}
	if o.Latest == nil || o.Latest.ID != taskID {
		return Result{}, reject("A newer review of this pull request exists.")
	}
	if t.Status == StatusCanceled { // a prune could empty an archived conversation while the card runs
		switch c := conversationStateOf(*t, s.taskEventsLocked(taskID)); {
		case c.Pruned:
			return Result{}, reject("The conversation of its canceled card was pruned; the card cannot run again.")
		case c.Archived:
			return Result{}, reject("The conversation of its canceled card is archived; restore it on the card first.")
		}
	}
	rule := map[string]string{StatusPending: MoveSchedule, StatusFailed: MoveRetry, StatusBlocked: MoveUnblock,
		StatusCanceled: MoveReviewAgain}[t.Status]
	if rule == "" {
		return s.result(""), nil
	}
	e, ok := s.moveTaskWithLocked(taskID, StatusReady, rule, EventPayload{Actor: actorAlias(actor)})
	if !ok {
		return Result{}, reject("The card could not be made ready.")
	}
	t.BlockReason = "" // an old reason would read as this attempt's
	return s.result("", e), nil
}

func (s *ArcadeStore) ReadyReviewCard(ctx context.Context, productID, taskID, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.ReadyReviewCard(ctx, productID, taskID, actor) })
}

func (readOnly) ReadyReviewCard(context.Context, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
