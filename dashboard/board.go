package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
)

// The board. M14.6, D-061, I-9, I-10, BR-43.
//
// A product's kanban is a PROJECTION of its task graph, never a second source
// of truth (D-001): columns are groups of task statuses, lanes are stories,
// and a move is a REQUEST the task state machine may refuse. A refused move
// writes nothing and answers 409, so a client board rolls back. Some columns
// are owned by something else and are never drop targets: the scheduler owns
// PENDING to READY (dependencies), the budget guard owns DEFERRED.
//
// The JSON shape is the sisflow REST provider's -- GET …/board answers
// {columns, rows, cards}, PUT …/cards/{id}/move takes {column, row, index} --
// so the server-rendered board ships first and a richer client can replace
// its front end without touching this file (OQ-25).

// BoardColumn is one column. Statuses are the task statuses it shows.
type BoardColumn struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Statuses []string `json:"-"`
	AddCard  bool     `json:"addCard"` // always false: cards are planned, not created here
}

// BoardRow is one swimlane: a story, or "plan" for the tasks around the stories.
type BoardRow struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// BoardCard is one task.
type BoardCard struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Column string `json:"column"`
	// Row is the card's lane. Board always sets it (laneOf never returns "");
	// the paged document (D-095) has no lanes and leaves it out.
	Row    string `json:"row,omitempty"`
	Status string `json:"status"` // the exact status; a column groups several
	Role   string `json:"role"`
	Rank   int    `json:"rank"`
	// Labels say what kind of work the card is (D-088): a closed vocabulary,
	// rendered as chips. Empty on a card that predates it.
	Labels []string `json:"labels,omitempty"`
	// Severity is the reviewer's level from the severity:* label (D-102), and
	// Chips the labels without it, for the templates. JSON keeps Labels whole.
	Severity string   `json:"severity,omitempty"`
	Chips    []string `json:"-"`
	// PRLabels are the GitHub labels of the card's pull request (D-158, labelfilter.go). Set by BoardPage and
	// BoardCard only.
	PRLabels LabelChips `json:"prLabels,omitempty"`
	// ReviewRef is the pull request Review now is offered for on this card, "" for no button (D-171,
	// boardreview.go). Only offerReviews sets it, for a viewer who may press it; reviewable is what it asks.
	ReviewRef  string `json:"reviewRef,omitempty"`
	reviewable *PullRequest
	// Vendor is where the card's next turn goes under the product's policy
	// (M16): claude or antigravity.
	Vendor string `json:"vendor"`
	// Qa is the case count of the epic this card automates, when it is one
	// (qacatalog.go). Display only: it is filled at read time from the catalog
	// and nothing about it is stored on, or ever moves, the task (BR-54).
	Qa *BoardQa `json:"qa,omitempty"`
	// Repo is the repository the card is worked in and what relates to it (D-139,
	// cardrepo.go): derived from the card's key at read time, display only, never stored.
	Repo *CardRepo `json:"repo,omitempty"`
	// Moves are the columns this card may be moved to now, for a client
	// that renders only legal actions. The server checks again either way.
	Moves []string `json:"moves"`
	// Trimmed says why a column the table allows is not in Moves: the sentence
	// of the read-time rule that removed it (withoutMoveWhy). Display only, so a
	// menu can give the same reason the 409 would.
	Trimmed map[string]string `json:"trimmed,omitempty"`
	// Timing is the card's timing summary (D-081, timing.go): display only,
	// derived from the event stream at read time.
	Timing *CardTimingSummary `json:"timing,omitempty"`
	// Conversation says whether the card has attempts to read and whether its
	// conversation is archived or pruned (D-082). Set for every card with a
	// run; the chip shows only for an active one.
	Conversation *BoardConversation `json:"conversation,omitempty"`
	// Reason is why a BLOCKED card is held: its BlockReason. Display only,
	// read-time decoration (sendback.go, decorateCardsGate).
	Reason string `json:"reason,omitempty"`
	// SendBack is set on a review the design gate blocked with
	// design-blocked: whether its design may be sent back now (D-084).
	SendBack *BoardSendBack `json:"sendBack,omitempty"`
	// Story, Workflow and Updated are set by BoardPage and BoardCard only
	// (D-095, board_page.go), so the document Board returns does not change.
	// Story is the story id ("" for the plan); Updated is the Seq of the task's
	// last state change.
	Story    string `json:"story,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Updated  int    `json:"updated,omitempty"`
	// UpdatedAt is when that last state change happened, unix seconds; the
	// table's "Changed" column.
	UpdatedAt int64 `json:"updatedAt,omitempty"`
	// UnitDefect marks a card of a unit defect (D-105): read-time decoration, so a
	// viewer who is not an auto-fix admin is not offered its cancel.
	UnitDefect bool `json:"-"`
}

// BoardConversation is a card's conversation, as the board shows it.
type BoardConversation struct {
	Attempts int  `json:"attempts"`
	Archived bool `json:"archived"`
	Pruned   bool `json:"pruned"`
}

// BoardSendBack is a design-blocked review card's send-back state (D-084).
type BoardSendBack struct {
	Design string `json:"design"` // the design task id
	Sent   int    `json:"sent"`   // send-backs so far
	Cap    int    `json:"cap"`    // maxDesignSendBacks
	Open   bool   `json:"open"`   // Sent < Cap
}

// BoardQa is an epic card's live roll-up from the QA catalog.
type BoardQa struct {
	Epic      string `json:"epic"`
	Cases     int    `json:"cases"`
	Automated int    `json:"automated"`
	Fail      int    `json:"fail"`
	Pct       int    `json:"pct"`
}

// Board is a product's board.
type Board struct {
	ProductID string        `json:"productId"`
	Columns   []BoardColumn `json:"columns"`
	Rows      []BoardRow    `json:"rows"`
	Cards     []BoardCard   `json:"cards"`
	// Workflows are the product's workflows' timing totals (D-081).
	Workflows []WorkflowTiming `json:"workflows"`
}

// CardMove is the body of PUT …/cards/{id}/move.
type CardMove struct {
	Column string `json:"column"`
	Row    string `json:"row"`
	Index  int    `json:"index"`
	// Actor and Admin are the session's account and whether it is an auto-fix
	// admin (D-105 §7.3): filled by the handler, never read from the body.
	Actor string `json:"-"`
	Admin bool   `json:"-"`
}

// Column ids.
const (
	ColBacklog  = "backlog"
	ColReady    = "ready"
	ColWorking  = "working"
	ColNeedsYou = "needs-you"
	ColReview   = "review"
	ColMergeOK  = "merge-ok"
	ColBlocked  = "blocked"
	ColFailed   = "failed"
	ColDone     = "done"
	ColCanceled = "canceled"

	PlanLane = "plan"
)

var boardColumns = []BoardColumn{
	{ID: ColBacklog, Label: "Backlog", Statuses: []string{StatusPending}},
	{ID: ColReady, Label: "Ready", Statuses: []string{StatusReady}},
	{ID: ColWorking, Label: "Working", Statuses: []string{StatusDispatched, StatusRunning}},
	// M15: an agent that asked the operator a question waits here (BR-44).
	{ID: ColNeedsYou, Label: "Needs you", Statuses: []string{StatusAwaitingInput}},
	{ID: ColReview, Label: "Review", Statuses: []string{StatusReview}},
	// D-156: no status of its own. A card in REVIEW whose pull request's AI review was clean is shown here
	// (mergeOKLocked); everything that speaks of a status goes on saying review.
	{ID: ColMergeOK, Label: "Merge OK", Statuses: []string{}},
	{ID: ColBlocked, Label: "Blocked", Statuses: []string{StatusBlocked, StatusDeferred}},
	{ID: ColFailed, Label: "Failed", Statuses: []string{StatusFailed}},
	{ID: ColDone, Label: "Done", Statuses: []string{StatusDone}},
	{ID: ColCanceled, Label: "Canceled", Statuses: []string{StatusCanceled}},
}

func columnOf(status string) string {
	for _, c := range boardColumns {
		for _, st := range c.Statuses {
			if st == status {
				return c.ID
			}
		}
	}
	return ColBacklog
}

func laneOf(t TaskRecord) string {
	if t.Story == "" {
		return PlanLane
	}
	return t.Story
}

// Board actions, the Rule of TaskMoved.
const (
	MoveDispatch = "dispatch"
	MoveApprove  = "approve"
	MoveRedo     = "redo"
	MoveRetry    = "retry"
	MoveUnblock  = "unblock"
	MoveCancel   = "cancel"
	// MoveAnswer is the only way out of AWAITING_INPUT but cancel (M15).
	MoveAnswer = "answer"
	// MoveSendBack sends a design the review blocked back to its author
	// (D-084): the design DONE -> READY, the review BLOCKED -> PENDING. It is
	// not one of legalMove's column moves; it has its own route.
	MoveSendBack = "send-back"
	// MoveReviewAgain reopens a canceled review card by Review now (D-174): the one exit from CANCELED.
	MoveReviewAgain = "review-again"
)

// The other actors that move a task, named in TaskMoved's Rule (T-164). The
// board's actions above are the operator's; these are the machine's. Recovery
// reuses RuleAdopted and RuleRequeued from turns.go.
const (
	MoveSchedule     = "schedule"      // the scheduler: PENDING -> READY -> DISPATCHED
	MoveStart        = "start"         // the runner: DISPATCHED -> RUNNING
	MoveExit         = "exit"          // the runner: RUNNING -> REVIEW | BLOCKED | FAILED | AWAITING_INPUT
	MoveRefused      = "refused"       // a dispatch the egress pass or the drift gate refused
	MoveNotStarted   = "not-started"   // a dispatched turn that never reached the gateway
	MoveDriftRelease = "drift-release" // a sync released what Blueprint drift had blocked
	// MoveAutoFix is the automatic dispatch of a defect card (D-091), behind the
	// product's switch and caps (autofix.go).
	MoveAutoFix = "autofix"
)

// legalMove is the table (D-061). It answers the action a move means, or the
// reason it is refused. The state machine is still asked afterwards: this
// table says what an operator may REQUEST, taskTransitions what may happen.
func legalMove(t TaskRecord, to string) (string, string) {
	from := columnOf(t.Status)
	switch {
	case to == ColMergeOK:
		return "", whyIntoMergeOK
	case t.Status == StatusDeferred || (to == ColBlocked && from != ColBlocked):
		return "", "the budget guard and the runner own blocked and deferred work; a card cannot be dropped there"
	case to == ColNeedsYou:
		return "", "only an agent puts a card here, by asking a question; it cannot be dropped there"
	case from == ColNeedsYou && to != ColCanceled:
		return "", "the agent is waiting on your answer; answer its question to move the card on"
	case from == ColDone || from == ColCanceled:
		return "", "a " + strings.ToLower(t.Status) + " task is finished; plan a new task instead"
	case to == ColBacklog || (from == ColBacklog && to == ColReady):
		return "", "the scheduler moves work between backlog and ready, by its dependencies"
	case from == ColReady && to == ColWorking:
		return MoveDispatch, ""
	case from == ColReview && to == ColDone:
		return MoveApprove, ""
	case from == ColReview && to == ColReady:
		return MoveRedo, ""
	case from == ColFailed && to == ColReady:
		return MoveRetry, ""
	case from == ColBlocked && to == ColReady:
		return MoveUnblock, ""
	case to == ColCanceled && from == ColWorking:
		return "", "a live turn cannot be stopped through the gateway (OQ-26); cancel it when it ends"
	case to == ColCanceled:
		return MoveCancel, ""
	}
	return "", fmt.Sprintf("a card cannot move from %s to %s", from, to)
}

// The sentences of Merge OK (D-156, docs/designs/merge-ok.md §2).
const (
	whyIntoMergeOK  = "GAOS puts a card here when the AI review of its pull request found no issues."
	whyDoneMergeOK  = "Merge the pull request; the card then moves to Done by itself."
	whyBackMergeOK  = "GAOS moves it back when the pull request can no longer be merged."
	whyOrderMergeOK = "Cards in Merge OK cannot be reordered."
	whyMerging      = "The pull request is being merged."
	// refusalMergeOK is the key of the column's own refusals in the client's document, beside the statuses.
	refusalMergeOK = "MERGE-OK"
)

// legalMergeOK is legalMove for a card in Merge OK: from there it runs again or is canceled.
func legalMergeOK(t TaskRecord, to string) (string, string) {
	switch to {
	case ColMergeOK:
		return "", whyOrderMergeOK
	case ColReview:
		return "", whyBackMergeOK
	case ColDone:
		return "", whyDoneMergeOK
	}
	return legalMove(t, to)
}

// intoMergeOK shows a card in the column.
func (c *BoardCard) intoMergeOK(t TaskRecord) {
	c.Column, c.Moves = ColMergeOK, nil
	for _, col := range boardColumns {
		if a, _ := legalMergeOK(t, col.ID); a != "" {
			c.Moves = append(c.Moves, col.ID)
		}
	}
}

func legalMoves(t TaskRecord) []string {
	var out []string
	for _, c := range boardColumns {
		if c.ID == columnOf(t.Status) {
			continue
		}
		if a, _ := legalMove(t, c.ID); a != "" {
			out = append(out, c.ID)
		}
	}
	return out
}

// Board projects a product's tasks. Read-only.
func (s *MemStore) Board(ctx context.Context, productID string) (Board, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Board{}, ErrNotFound
	}
	b := boardOf(productID, m, s.tasks, s.mergeOKLocked(productID))
	if prof, ok := s.defaultAIProfileLocked(); ok {
		prov := prof.PrimaryProvider()
		for i := range b.Cards {
			b.Cards[i].Vendor = prov
		}
	}
	byID := s.productTasksLocked(productID)
	s.decorateCardsWorkerLocked(b.Cards)
	s.decorateBoardQa(&b, m)
	s.decorateBoardTiming(&b, productID, time.Now().Unix())
	s.decorateCardsConversation(b.Cards, byID)
	s.decorateCardsGate(b.Cards, byID)
	s.decorateCardsUnit(b.Cards, byID)
	s.decorateCardsRepoLocked(b.Cards, byID, m, productID, nil)
	return b, nil
}

// boardOf is the projection itself, pure: the master's stories are the lanes
// and the product's tasks are the cards. The live board passes the store's
// tasks and the task fold's test passes the folded ones (TC-308), so the two
// are compared through one function rather than two that could drift apart.
//
// mergeOK are the cards of that column; a replay has none.
func boardOf(productID string, m *Master, tasks []TaskRecord, mergeOK map[string]bool) Board {
	// Cards is never nil: a product with no tasks answers "cards": [], not
	// null, which a client board iterating it would fall over on.
	b := Board{ProductID: productID, Columns: boardColumns, Cards: []BoardCard{}}
	b.Rows = append(b.Rows, BoardRow{ID: PlanLane, Label: "Plan"})
	for _, st := range m.Stories {
		b.Rows = append(b.Rows, BoardRow{ID: st.ID, Label: st.ID + " · " + st.Want})
	}
	for _, t := range tasks {
		if t.DeskID != productID {
			continue
		}
		b.Cards = append(b.Cards, BoardCard{ID: t.ID, Label: t.Title, Column: columnOf(t.Status), Row: laneOf(t),
			Status: t.Status, Role: t.Role, Rank: t.Rank, Labels: t.Labels,
			Severity: severityOf(t.Labels), Chips: withoutSeverity(t.Labels),
			Vendor: m.Vendors.VendorFor(t.Role), Moves: legalMoves(t)})
		if mergeOK[t.ID] {
			b.Cards[len(b.Cards)-1].intoMergeOK(t)
		}
	}
	order := map[string]int{}
	for i, c := range boardColumns {
		order[c.ID] = i
	}
	sort.SliceStable(b.Cards, func(i, j int) bool {
		a, c := b.Cards[i], b.Cards[j]
		if a.Column != c.Column {
			return order[a.Column] < order[c.Column]
		}
		return a.Rank < c.Rank
	})
	return b
}

// moveIsDispatch says whether a board move is "ready -> working", the one move that runs
// the egress pass and may start a turn. It reads the same rule MoveCard applies.
func (s *MemStore) moveIsDispatch(productID, taskID string, mv CardMove) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for k := range s.tasks {
		t := s.tasks[k]
		if t.ID != taskID || t.DeskID != productID {
			continue
		}
		if mv.Column == "" || mv.Column == columnOf(t.Status) {
			return false
		}
		action, _ := legalMove(t, mv.Column)
		return action == MoveDispatch
	}
	return false
}

// MoveCard is a move on the board: a request (BR-43). A refusal writes no
// event and returns ErrRejected with the reason, which the route answers 409.
func (s *MemStore) MoveCard(ctx context.Context, productID, taskID string, mv CardMove) (Result, error) {
	s.mu.Lock()
	i := -1
	for k := range s.tasks {
		if s.tasks[k].ID == taskID && s.tasks[k].DeskID == productID {
			i = k
		}
	}
	if i < 0 {
		s.mu.Unlock()
		return Result{}, ErrNotFound
	}
	t := s.tasks[i]
	if mv.Row != "" && mv.Row != laneOf(t) {
		s.mu.Unlock()
		return Result{}, reject("a card's lane is its story, which is a fact of the plan; it cannot be moved to another lane")
	}
	if s.mergingLocked(t) {
		s.mu.Unlock()
		return Result{}, reject(whyMerging)
	}
	if s.mergeOKLocked(productID)[t.ID] {
		if a, why := legalMergeOK(t, cmp.Or(mv.Column, ColMergeOK)); a == "" {
			s.mu.Unlock()
			return Result{}, reject(why)
		}
	}
	if mv.Column == "" || mv.Column == columnOf(t.Status) {
		defer s.mu.Unlock()
		return s.reorderLocked(productID, t, mv.Index), nil
	}
	action, why := legalMove(t, mv.Column)
	if action == "" {
		s.mu.Unlock()
		return Result{}, reject(why)
	}
	// D-105 §7.3: a held unit-test card is released or cancelled by an auto-fix admin
	// only, and no card of a unit defect is cancelled by anyone else.
	unitDef := s.unitDefectOfLocked(&t)
	held := t.Status == StatusBlocked && t.BlockReason == ReasonUnitHeld
	if ((held && (action == MoveUnblock || action == MoveCancel)) || (unitDef != nil && action == MoveCancel)) && !mv.Admin {
		s.mu.Unlock()
		return Result{}, ErrUnitHeld
	}
	if action == MoveDispatch {
		s.mu.Unlock()
		return s.dispatchNow(ctx, productID, taskID)
	}
	// M17: a task the design gate is holding cannot be unblocked by hand
	// while its review has not resolved. The gate releases it, and it releases
	// it because the review cleared -- not because somebody moved a card.
	if action == MoveUnblock {
		if gated, review := s.gateHoldsLocked(&t); gated {
			s.mu.Unlock()
			return Result{}, reject(gateHeldWhy(t.ID, review))
		}
		// D-084: a review blocked by its own verdict is never re-run on the
		// same design. The way out is to send the design back.
		if taskKind(t.Kind) == TaskKindReview && t.BlockReason == ReasonDesignBlocked {
			s.mu.Unlock()
			return Result{}, reject(designBlockedUnblockWhy(t.ID))
		}
	}
	// D-084 (D-069 clause 6): the gate is the only writer of DONE for a design
	// or a review task. An approval would let a revision that delivered no
	// design reach DONE, and its review would run on the previous one.
	if action == MoveApprove {
		if k := taskKind(t.Kind); k == TaskKindDesign || k == TaskKindReview {
			s.mu.Unlock()
			return Result{}, reject(gateOwnsDoneWhy(t.ID, k))
		}
	}
	to := map[string]string{MoveApprove: StatusDone, MoveRedo: StatusReady, MoveRetry: StatusReady,
		MoveUnblock: StatusReady, MoveCancel: StatusCanceled}[action]
	if err := canMoveTask(t, to); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	var e Event
	var closed []Defect
	var extra []Event
	switch {
	case held:
		// An admin's release or cancel of a held card names the admin (BR-48), and a
		// cancel closes the defect: it is how a marked defect is closed.
		alias := actorAlias(mv.Actor)
		e, _ = s.moveTaskWithLocked(taskID, to, RuleUnitRelease, EventPayload{Actor: alias})
		if action == MoveCancel && unitDef != nil && !defectFinal(unitDef.State) {
			extra = append(extra, s.setDefectStateLocked(unitDef, DefectStateClosed, RuleUnitRelease, alias))
			closed = append(closed, unitDef.Clone())
		}
	case unitDef != nil:
		e, _ = s.moveTaskWithLocked(taskID, to, action, EventPayload{Actor: actorAlias(mv.Actor)})
	default:
		e, _ = s.moveTaskLocked(taskID, to, action)
	}
	// An unblock ends the block, and its reason with it: a reason on a BLOCKED
	// card always belongs to the block it is in (D-084).
	// The one exception is the case the automation planner named (D-111 §7.5): the release is what
	// starts it, so the e2e card keeps it until the QA job's own reason replaces it.
	if action == MoveUnblock {
		if p := s.taskByIDLocked(taskID); p != nil && !strings.HasPrefix(p.BlockReason, plannedReasonPrefix) {
			p.BlockReason = ""
		}
	}
	r := s.result(fmt.Sprintf("%s: %s.", taskID, action), append([]Event{e}, extra...)...)
	r.Defects = closed
	s.mu.Unlock()
	return r, nil
}

// reorderLocked places a card at index inside its column and renumbers the
// column. Caller holds s.mu.
func (s *MemStore) reorderLocked(productID string, t TaskRecord, index int) Result {
	col := columnOf(t.Status)
	index = reorderColumn(s.tasks, productID, t.ID, index)
	e := s.emit(TaskReordered, productID, fmt.Sprintf("%s moved to position %d in %s", t.ID, index+1, col), KindInfo,
		EventPayload{Task: t.ID, Version: index, Rule: col})
	return s.result("Card moved.", e)
}

// reorderColumn places the task at index inside its column and renumbers the
// column's ranks from zero. It answers the index it used, clamped. Pure over
// the slice it is given: the live board calls it on the store's tasks and the
// task fold replays TaskReordered through it, so a replayed column is ranked
// by the same rule as the live one (T-164).
func reorderColumn(tasks []TaskRecord, productID, taskID string, index int) int {
	self := -1
	for k := range tasks {
		if tasks[k].ID == taskID && tasks[k].DeskID == productID {
			self = k
		}
	}
	if self < 0 {
		return index
	}
	col := columnOf(tasks[self].Status)
	var idx []int
	for k := range tasks {
		if tasks[k].DeskID == productID && columnOf(tasks[k].Status) == col && k != self {
			idx = append(idx, k)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return tasks[idx[a]].Rank < tasks[idx[b]].Rank })
	if index < 0 || index > len(idx) {
		index = len(idx)
	}
	order := append(append(append([]int(nil), idx[:index]...), self), idx[index:]...)
	for rank, k := range order {
		tasks[k].Rank = rank
	}
	return index
}

// dispatchNow is the board's "ready → working": the scheduler's own route for
// one task, with every gate it applies -- the graph lease (BR-38), the drift
// gate (BR-39), the egress pass (BR-32), the readiness floor (BR-07) -- and the
// runner switch, which is the permission to spend. Under GAOS_RUNNER=manual
// this is the only route that spends (D-080, BR-56).
func (s *MemStore) dispatchNow(ctx context.Context, productID, taskID string) (Result, error) {
	return s.dispatch(ctx, productID, taskID, MoveDispatch, nil)
}

// dispatchClaim is the automatic path's extra gate (D-091, design §6.3). It runs
// inside dispatch's two locked sections with s.mu held: stamp=false only checks,
// stamp=true checks again and marks the task, under the same lock as the move.
type dispatchClaim func(t *TaskRecord, stamp bool) error

// dispatch is dispatchNow with the move rule and an optional claim. The
// operator's path passes MoveDispatch and no claim; the automatic path passes
// MoveAutoFix and a claim that re-checks the switch and the cap. Every other gate
// is the same function's, so neither path can skip one.
func (s *MemStore) dispatch(ctx context.Context, productID, taskID, move string, claim dispatchClaim) (Result, error) {
	s.mu.Lock()
	if !s.aiEnabled() {
		s.mu.Unlock()
		return Result{}, reject(aiOffRefusal + "; nothing is dispatched.")
	}
	ad := s.adapter
	if ad == nil {
		s.mu.Unlock()
		return Result{}, reject("no model adapter is configured (GAOS_MODEL_MODE); nothing can be dispatched")
	}
	if !runnerMaySpend() {
		s.mu.Unlock()
		return Result{}, reject("the runner is off (GAOS_RUNNER); dispatching spends money and needs it on or manual")
	}
	// BR-07, which the scheduler applies on every pass (scheduler.go) and this
	// route did not: under manual a card can sit in ready long after the
	// record it was readied against has decayed.
	if m := s.masterPtr(productID); m != nil {
		if score := m.ReadinessScore(); score < PlanFloor {
			s.mu.Unlock()
			return Result{}, reject(fmt.Sprintf(
				"readiness %d is below the planning floor of %d; nothing is dispatched (BR-07)", score, PlanFloor))
		}
	}
	card := s.taskPtr(taskID)
	if card == nil || card.DeskID != productID {
		s.mu.Unlock()
		return Result{}, ErrNotFound
	}
	main := s.usesMainLocked(card)
	if err := s.admitLocked(productID, taskID, 0, main, move); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	if claim != nil {
		if s.gatewayPausedLocked() {
			s.mu.Unlock()
			return Result{}, reject("ai-manager could not be reached; automatic starts wait")
		}
		if err := claim(card, false); err != nil {
			s.mu.Unlock()
			return Result{}, err
		}
	}
	if _, drift := s.blueprintGate(productID); drift != nil {
		s.mu.Unlock()
		return Result{}, reject(drift.Reason)
	}
	// M17: the board's dispatch route applies the lease, the drift gate and
	// the egress pass, and until now no dependency check at all -- so a card
	// could be dispatched while its review had not resolved, and the gate would
	// never run. This is the same rule the scheduler applies
	// (scheduler.go:363-376), read through the same helper.
	if waiting := s.unmetDepsLocked(taskID); len(waiting) > 0 {
		s.mu.Unlock()
		return Result{}, reject(fmt.Sprintf(
			"%s waits on %s, and a task whose prerequisite is not done is not dispatched.",
			taskID, strings.Join(waiting, ", ")))
	}
	if err := s.canStartRepositoryTaskLocked(productID, taskID); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	// A card whose packet context is built outside the lock (a test planner's bundle, a reviewer's
	// pull request, an automation planner's change) waits for it on every path, the board's too:
	// the cache is in memory, so after a restart the poller rebuilds it on its next tick, and a
	// card started before that ran on the "context unavailable" fallback and closed DONE empty.
	if t := s.taskPtr(taskID); t != nil && !apiContextReady(t) {
		s.mu.Unlock()
		return Result{}, reject(taskID + "'s context is not built yet; it is rebuilt within a minute, then start it again")
	}
	if card.Status != StatusReady {
		s.mu.Unlock()
		return Result{}, reject(fmt.Sprintf("%s is no longer ready (it is %s)", taskID, card.Status))
	}
	attempt := s.nextAttemptLocked(taskID)
	// D-149: with light workers configured, the place of a light card is chosen here, once, and
	// taken under this lock.
	var place lightChoice
	pool := false
	if !main && taskKind(card.Kind) != TaskKindReview {
		if workers, _ := s.lightPoolLocked(productID); len(workers) > 0 {
			pool = true
			ok := false
			if place, ok = s.chooseWorkerLocked(card, true); !ok {
				s.mu.Unlock()
				return Result{}, noWorkerFree(taskID)
			}
		}
	}
	token := s.beginStartLocked(taskID, main)
	s.starting[taskID] = start{token: token, main: main, worker: place.worker, resume: place.resume}
	s.mu.Unlock()
	started := false
	defer func() {
		if !started {
			s.endStart(taskID, token)
		}
	}()

	d := Dispatch{TaskID: taskID, DeskID: productID}
	var c Cleared
	var v EgressVerdict
	var err error
	if pool {
		c, v, err = s.clearLight(ctx, d, attempt, place)
	} else {
		c, v, err = s.clearFor(ctx, d, attempt)
	}
	if wait := (*prepareWait)(nil); errors.As(err, &wait) {
		return Result{}, wait // not a refusal: the card stays READY and the desk is untouched
	}
	if wait := (*startWait)(nil); errors.As(err, &wait) {
		return Result{}, wait // the same
	}
	if err != nil {
		s.refuseDispatch(d, v)
		if move == MoveAutoFix || move == MoveAPI {
			s.mu.Lock()
			if t := s.taskPtr(taskID); t != nil {
				t.BlockReason = BlockEgress
			}
			s.mu.Unlock()
		}
		return Result{}, reject(v.Reason)
	}
	// The claim (BR-38) is made atomic with the move: the lock was dropped for
	// the egress pass, and two dispatches in one product could both have
	// passed the check above. Re-check under the lock that takes the move, and
	// start no turn unless this call is the one that moved the task.
	s.mu.Lock()
	// Where it runs is now a fact of the packet, and no longer a forecast.
	main = !isRunWorkspace(c.Packet().WorkspaceID) && c.Packet().Kind != TaskKindReview
	st := s.starting[taskID]
	st.main = main
	s.starting[taskID] = st
	if err := s.admitLocked(productID, taskID, token, main, move); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	// D-149: the setting, the limit or the profile may have changed while the worker prepared.
	if w := c.Packet().Worker; w != "" && !s.lightWorkerListedLocked(productID, w) {
		s.mu.Unlock()
		return Result{}, noWorkerFree(taskID)
	}
	t := s.taskPtr(taskID)
	if err := s.canStartRepositoryTaskLocked(productID, taskID); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	prevAuto := t.AutoAt
	if claim != nil {
		if err := claim(t, true); err != nil {
			s.mu.Unlock()
			return Result{}, err
		}
	}
	e, moved := s.moveTaskLocked(taskID, StatusDispatched, move)
	if !moved {
		t.AutoAt = prevAuto
		s.mu.Unlock()
		return Result{}, reject(fmt.Sprintf("%s is no longer ready (it is %s)", taskID, t.Status))
	}
	r := s.result(taskID+": dispatched.", e)
	if s.reserved[productID].taskID == taskID {
		delete(s.reserved, productID) // its turn came; a later retry asks again
	}
	started = true // from here superviseRun ends the start, once the run is recorded
	s.mu.Unlock()
	go func() {
		defer s.endStart(taskID, token)
		if _, err := s.superviseRun(context.WithoutCancel(ctx), ad, productID, c, attempt); err != nil {
			log.Printf("board: %s did not start: %s", taskID, capRunes(err.Error(), 300))
			s.backToReady(taskID, err)
		}
	}()
	return r, nil
}

// withoutMoveWhy removes col from the card's moves and records why, in one step,
// so a read-time trim cannot drop a move without a reason. It records only when
// col was in Moves: a column the table had already refused keeps the table's own
// sentence (refusals.byStatus), not the trim's.
func withoutMoveWhy(c *BoardCard, col, why string) {
	for _, m := range c.Moves {
		if m == col {
			c.Moves = withoutMove(c.Moves, col)
			if c.Trimmed == nil {
				c.Trimmed = map[string]string{}
			}
			c.Trimmed[col] = why
			return
		}
	}
}

// cardActionRefusals are the sentences for the card operations a board does not
// have. The 409 of handleCardRefused and the refusals document read this one
// variable, so a notice and a response cannot differ.
var cardActionRefusals = map[string]string{
	http.MethodPost:   "cards are planned from the product's stories, not created on the board",
	http.MethodPut:    "a card is the task's plan; it is not edited on the board",
	http.MethodDelete: "a task is canceled, not deleted; move it to canceled",
}

// boardRefusalDoc is what the paged board document sends so a client can say why
// a move is not offered: the columns some status can reach, the table's refusal
// per status and target column, and the sentence for the two card actions a menu
// shows. Constants of the source, the same for every viewer.
type boardRefusalDoc struct {
	Targets  []string                     `json:"targets"`
	ByStatus map[string]map[string]string `json:"byStatus"`
	Actions  map[string]string            `json:"actions"`
}

// boardRefusalsDoc is built once: its inputs are constants.
var boardRefusalsDoc = boardRefusals()

// boardRefusals walks legalMove over every status and column. A column is a
// target when some status other than its own can be moved there; byStatus holds
// the reason only for a target column that the status is refused.
func boardRefusals() boardRefusalDoc {
	doc := boardRefusalDoc{Targets: []string{}, ByStatus: map[string]map[string]string{},
		Actions: map[string]string{
			"edit":   cardActionRefusals[http.MethodPut],
			"delete": cardActionRefusals[http.MethodDelete],
		}}
	target := map[string]bool{}
	for _, s := range taskStatuses() {
		for _, c := range boardColumns {
			if c.ID == columnOf(s) {
				continue
			}
			if a, _ := legalMove(TaskRecord{Status: s}, c.ID); a != "" {
				target[c.ID] = true
			}
		}
	}
	for _, c := range boardColumns {
		if target[c.ID] {
			doc.Targets = append(doc.Targets, c.ID)
		}
	}
	for _, s := range taskStatuses() {
		for _, c := range doc.Targets {
			if c == columnOf(s) {
				continue
			}
			if a, why := legalMove(TaskRecord{Status: s}, c); a == "" {
				if doc.ByStatus[s] == nil {
					doc.ByStatus[s] = map[string]string{}
				}
				doc.ByStatus[s][c] = why
			}
		}
	}
	doc.ByStatus[refusalMergeOK] = map[string]string{}
	for _, c := range doc.Targets {
		if a, why := legalMergeOK(TaskRecord{Status: StatusReview}, c); a == "" {
			doc.ByStatus[refusalMergeOK][c] = why
		}
	}
	return doc
}
