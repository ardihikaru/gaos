package main

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Card timing. D-081, docs/designs/card-timing.md.
//
// How long a card spent in each status, which move took it there, and how much
// of its lead time no AI was working on it. Everything here is DERIVED from
// the event stream -- the task's TaskPlanned and TaskMoved events -- and its
// run records. Nothing is stored: a stored rollup would be a second source of
// truth for something the stream already says (D-001).
//
// The clock is Event.At, the app's wall clock at emit. Rows written before
// v0.41.0 have none and read the database's ts instead (store_arcade.go,
// load), corrected by the database's zone (tzOffset).

// Segment buckets: every second of a card's lead time lands in exactly one.
const (
	BucketAI       = "ai"       // DISPATCHED, RUNNING: a turn is in flight
	BucketOperator = "operator" // AWAITING_INPUT, REVIEW, FAILED; READY unless the runner is on
	BucketQueued   = "queued"   // READY under GAOS_RUNNER=on: the scheduler dispatches it
	BucketBlocked  = "blocked"  // BLOCKED, DEFERRED
	BucketBacklog  = "backlog"  // PENDING
	BucketDone     = "done"     // DONE, CANCELED: terminal, always 0 s
)

// CardTimingSummary is what every card carries on the board.
type CardTimingSummary struct {
	Known                  bool    `json:"known"`
	Complete               bool    `json:"complete"`
	Reason                 string  `json:"reason,omitempty"`
	Status                 string  `json:"status"`
	Finished               bool    `json:"finished"`
	CreatedAt              int64   `json:"createdAt"`
	FinishedAt             int64   `json:"finishedAt,omitempty"`
	AsOf                   int64   `json:"asOf"`
	LeadSeconds            int64   `json:"leadSeconds"`
	AISeconds              int64   `json:"aiSeconds"`
	IdleSeconds            int64   `json:"idleSeconds"`
	WaitingOperatorSeconds int64   `json:"waitingOperatorSeconds"`
	QueuedSeconds          int64   `json:"queuedSeconds"`
	BlockedSeconds         int64   `json:"blockedSeconds"`
	BacklogSeconds         int64   `json:"backlogSeconds"`
	Attempts               int     `json:"attempts"`
	TokensIn               int64   `json:"tokensIn"`
	TokensOut              int64   `json:"tokensOut"`
	CostMeasuredUSD        float64 `json:"costMeasuredUsd"`
	CostEstimatedUSD       float64 `json:"costEstimatedUsd"`
	CostUnavailable        int     `json:"costUnavailable"`
	LeadText               string  `json:"leadText"`
	TitleText              string  `json:"title"`
}

// TimingSegment is one stay in one status.
type TimingSegment struct {
	Status    string `json:"status"`
	From      string `json:"from"`
	Rule      string `json:"rule"`
	EnteredAt int64  `json:"enteredAt"`
	LeftAt    int64  `json:"leftAt"`
	Seconds   int64  `json:"seconds"`
	Open      bool   `json:"open"`
	Bucket    string `json:"bucket"`
}

// AttemptTiming is one attempt, as the HTTP surface may show it. It is an
// ALLOWLIST built field by field from TaskRunRecord: the session id, request
// id, log ref, workspace, slice digest, failure signature, invocation, pinned
// version and exit code never leave the store through it (SEC-1 of the
// design's review).
type AttemptTiming struct {
	Attempt   int     `json:"attempt"`
	Status    string  `json:"status"`
	Model     string  `json:"model"`
	Provider  string  `json:"provider"`
	StartedAt int64   `json:"startedAt"`
	EndedAt   int64   `json:"endedAt,omitempty"`
	Seconds   int64   `json:"seconds"`
	TokensIn  int64   `json:"tokensIn"`
	TokensOut int64   `json:"tokensOut"`
	CostUSD   float64 `json:"costUsd"`
	CostBasis string  `json:"costBasis"`
}

// CardTiming is one card's whole timing history.
type CardTiming struct {
	CardTimingSummary
	TaskID   string          `json:"taskId"`
	Segments []TimingSegment `json:"segments"`
	Runs     []AttemptTiming `json:"runs"`
	Workflow *WorkflowTiming `json:"workflow,omitempty"`
}

// WorkflowTiming rolls a workflow's cards up.
type WorkflowTiming struct {
	ID          string `json:"id"`
	Known       bool   `json:"known"`
	Cards       int    `json:"cards"`
	Done        int    `json:"done"`
	Finished    bool   `json:"finished"`
	StartedAt   int64  `json:"startedAt"`
	FinishedAt  int64  `json:"finishedAt,omitempty"`
	LeadSeconds int64  `json:"leadSeconds"`
	AISeconds   int64  `json:"aiSeconds"`
	IdleSeconds int64  `json:"idleSeconds"`
}

// bucketOf says where a status's seconds go. READY depends on who acts next:
// under GAOS_RUNNER=on the scheduler dispatches it; under manual (D-080) only
// the operator does, and under off nothing will until the operator turns the
// runner on.
func bucketOf(status, mode string) string {
	switch status {
	case StatusDispatched, StatusRunning:
		return BucketAI
	case StatusAwaitingInput, StatusReview, StatusFailed:
		return BucketOperator
	case StatusReady:
		if mode == RunnerOn {
			return BucketQueued
		}
		return BucketOperator
	case StatusBlocked, StatusDeferred:
		return BucketBlocked
	case StatusDone, StatusCanceled:
		return BucketDone
	}
	return BucketBacklog
}

func terminal(status string) bool { return status == StatusDone || status == StatusCanceled }

// plans reports whether a TaskPlanned event lists the task.
func plans(e Event, taskID string) bool {
	for _, pt := range e.Payload.Tasks {
		if pt.ID == taskID {
			return true
		}
	}
	return false
}

// cardTiming computes one card's timing history. Pure: it reads only its
// arguments and modifies none of them. t supplies the id, the product and the
// card's CURRENT status; events may hold anything -- only this product's
// TaskPlanned listing the task and TaskMoved naming it count, in Seq order.
func cardTiming(t TaskRecord, events []Event, runs []TaskRunRecord, now int64, mode string) CardTiming {
	evs := make([]Event, 0, 16)
	for _, e := range events {
		if e.DeskID != t.DeskID {
			continue
		}
		switch {
		case e.Type == TaskPlanned && plans(e, t.ID):
		case e.Type == TaskMoved && e.Payload.Task == t.ID && e.Payload.To != "":
		default:
			continue
		}
		evs = append(evs, e)
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].Seq < evs[j].Seq })

	ct := CardTiming{TaskID: t.ID, Segments: []TimingSegment{}, Runs: []AttemptTiming{}}
	ct.Status, ct.AsOf, ct.Known, ct.Complete = t.Status, now, true, true

	var eff int64 // the running maximum: a clock that steps back cannot open a negative interval
	cur := ""
	open := func(status, from, rule string, at int64) {
		ct.Segments = append(ct.Segments, TimingSegment{Status: status, From: from, Rule: rule,
			EnteredAt: at, Bucket: bucketOf(status, mode)})
		cur = status
	}
	closeAt := func(at int64) {
		if n := len(ct.Segments); n > 0 {
			s := &ct.Segments[n-1]
			s.LeftAt, s.Seconds = at, at-s.EnteredAt
			// A terminal segment that is left (a design sent back, D-084) is
			// booked as blocked: a convention that keeps the partition exact,
			// since BucketDone is in none of the sums. The time was the
			// review's turn and the operator's wait.
			if terminal(s.Status) {
				s.Bucket = BucketBlocked
			}
		}
	}
	for _, e := range evs {
		if e.At == 0 {
			ct.Known = false
		}
		if e.At > eff {
			eff = e.At
		}
		if cur == "" {
			ct.CreatedAt = eff
			if e.Type == TaskPlanned {
				open(StatusPending, "", "plan", eff)
				continue
			}
			// A stream that starts after the plan: open on the move's FROM half,
			// for no time at all, and say the history is not the whole story.
			from, _, _ := strings.Cut(e.Payload.Reason, "→")
			if from == "" {
				from = StatusPending
			}
			open(from, "", "", eff)
			ct.Complete, ct.Reason = false, "no plan event for this card"
		}
		if e.Type != TaskMoved || e.Payload.To == cur {
			continue
		}
		closeAt(eff)
		open(e.Payload.To, cur, e.Payload.Rule, eff)
	}

	if len(ct.Segments) == 0 {
		ct.Known, ct.Complete, ct.Reason = false, false, "no history for this card"
	} else {
		last := &ct.Segments[len(ct.Segments)-1]
		if terminal(last.Status) {
			last.LeftAt, last.Seconds = last.EnteredAt, 0
			ct.Finished, ct.FinishedAt = true, last.EnteredAt
		} else {
			last.Open = true
			if now > last.EnteredAt {
				last.Seconds = now - last.EnteredAt
			}
		}
		if last.Status != t.Status {
			ct.Complete = false
			ct.Reason = fmt.Sprintf("the history ends in %s but the card is %s; a move was not recorded", last.Status, t.Status)
			ct.Finished = terminal(t.Status)
		}
	}
	if !ct.Known {
		ct.Reason = "no time recorded for this card's history"
		if len(ct.Segments) == 0 {
			ct.Reason = "no history for this card"
		}
		ct.CreatedAt, ct.FinishedAt = 0, 0
		for i := range ct.Segments {
			ct.Segments[i].EnteredAt, ct.Segments[i].LeftAt, ct.Segments[i].Seconds = 0, 0, 0
		}
	}

	// The partition: every second of every segment in one bucket, and the lead
	// is their sum -- equal to (finished or now) - created by construction,
	// since the segments tile that interval with no gap and no overlap.
	if ct.Known {
		for _, s := range ct.Segments {
			switch s.Bucket {
			case BucketAI:
				ct.AISeconds += s.Seconds
			case BucketOperator:
				ct.WaitingOperatorSeconds += s.Seconds
			case BucketQueued:
				ct.QueuedSeconds += s.Seconds
			case BucketBlocked:
				ct.BlockedSeconds += s.Seconds
			case BucketBacklog:
				ct.BacklogSeconds += s.Seconds
			}
		}
		ct.LeadSeconds = ct.AISeconds + ct.WaitingOperatorSeconds + ct.QueuedSeconds + ct.BlockedSeconds + ct.BacklogSeconds
		ct.IdleSeconds = max(0, ct.LeadSeconds-ct.AISeconds)
	}

	rs := append([]TaskRunRecord(nil), runs...)
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Attempt < rs[j].Attempt })
	for _, r := range rs {
		if r.TaskID != t.ID {
			continue
		}
		a := AttemptTiming{Attempt: r.Attempt, Status: r.Status, Model: r.Model, Provider: r.Provider,
			StartedAt: r.StartedAt, EndedAt: r.EndedAt, TokensIn: r.TokensIn, TokensOut: r.TokensOut,
			CostUSD: r.CostUSD, CostBasis: r.CostBasis}
		switch {
		case r.EndedAt > 0 && r.StartedAt > 0:
			a.Seconds = max(0, r.EndedAt-r.StartedAt)
		case r.EndedAt == 0 && r.StartedAt > 0 && (r.Status == RunStatusStarted || r.Status == RunStatusRunning):
			a.Seconds = max(0, now-r.StartedAt)
		}
		ct.Runs = append(ct.Runs, a)
		ct.Attempts++
		ct.TokensIn += r.TokensIn
		ct.TokensOut += r.TokensOut
		// BR-31: a cost keeps its basis through every aggregation, so the
		// card carries one total per basis and never a blend of them.
		switch r.CostBasis {
		case CostMeasured:
			ct.CostMeasuredUSD += r.CostUSD
		case CostEstimated:
			ct.CostEstimatedUSD += r.CostUSD
		default:
			ct.CostUnavailable++
		}
	}

	ct.LeadText, ct.TitleText = "—", ct.Reason
	if ct.Known && ct.Complete {
		ct.LeadText = relSpan(time.Duration(ct.LeadSeconds) * time.Second)
		ct.TitleText = fmt.Sprintf("Lead %s · AI %s · idle %s — open the timing history",
			ct.LeadText, relSpan(time.Duration(ct.AISeconds)*time.Second), relSpan(time.Duration(ct.IdleSeconds)*time.Second))
	}
	return ct
}

// aiUnion is how long at least one of the cards had an agent at work. A second
// in which two worked counts once (D-146), or idle time would come out short.
func aiUnion(cards []CardTiming) int64 {
	var at [][2]int64
	for _, c := range cards {
		for _, g := range c.Segments {
			if g.Bucket == BucketAI && g.Seconds > 0 {
				at = append(at, [2]int64{g.EnteredAt, g.EnteredAt + g.Seconds})
			}
		}
	}
	sort.Slice(at, func(i, j int) bool { return at[i][0] < at[j][0] })
	var total, end int64
	for _, g := range at {
		if g[1] > end {
			total += g[1] - max(g[0], end)
			end = g[1]
		}
	}
	return total
}

// workflowTiming rolls one workflow's cards up.
func workflowTiming(id string, cards []CardTiming, now int64) WorkflowTiming {
	w := WorkflowTiming{ID: id, Known: true, Finished: len(cards) > 0}
	for _, c := range cards {
		w.Cards++
		if c.Status == StatusDone {
			w.Done++
		}
		if !c.Known || !c.Complete {
			w.Known = false
			continue
		}
		if w.StartedAt == 0 || c.CreatedAt < w.StartedAt {
			w.StartedAt = c.CreatedAt
		}
		if !c.Finished {
			w.Finished = false
		} else if c.FinishedAt > w.FinishedAt {
			w.FinishedAt = c.FinishedAt
		}
	}
	if !w.Known {
		return WorkflowTiming{ID: id, Cards: w.Cards, Done: w.Done}
	}
	end := now
	if w.Finished {
		end = w.FinishedAt
	} else {
		w.FinishedAt = 0
	}
	w.AISeconds = aiUnion(cards)
	w.LeadSeconds = max(0, end-w.StartedAt)
	w.IdleSeconds = max(0, w.LeadSeconds-w.AISeconds)
	return w
}

// tzOffset is the database's zone: how far its printed clock (parsed as UTC)
// is from the app's, rounded to the nearest quarter hour so a few seconds of
// skew between two hosts never becomes a correction.
func tzOffset(dbAsUTC, appNow int64) int64 {
	d := appNow - dbAsUTC
	const q = 900
	if d >= 0 {
		return (d + q/2) / q * q
	}
	return -((-d + q/2) / q * q)
}

// fmtDur is the timing sheet's duration: finer than relSpan, because a
// timeline of "<1m" rows tells nothing.
func fmtDur(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	switch {
	case sec < 60:
		return fmt.Sprintf("%ds", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm %02ds", sec/60, sec%60)
	case sec < 48*3600:
		return fmt.Sprintf("%dh %02dm", sec/3600, sec%3600/60)
	}
	return fmt.Sprintf("%dd %dh", sec/86400, sec%86400/3600)
}

func timingURL(productID, taskID string) string {
	return "ui/timing/" + url.PathEscape(productID) + "/" + url.PathEscape(taskID)
}

// conversationURL is a card's conversation sheet (D-082), escaped the same way.
func conversationURL(productID, taskID string) string {
	return "ui/conversation/" + url.PathEscape(productID) + "/" + url.PathEscape(taskID)
}

// sendBackURL is the send-back sheet's URL (D-084), both ids path-escaped.
func sendBackURL(productID, taskID string) string {
	return "ui/send-back/" + url.PathEscape(productID) + "/" + url.PathEscape(taskID)
}

// ---------- the store side ----------

// taskEventsLocked returns the events that can bear on one task: the
// TaskPlanned events listing it, and the TaskMoved, QuestionAsked,
// QuestionAnswered, ConversationArchived and ConversationPruned events naming
// it. The stream is unbounded, so it is never rescanned: the per-task index
// is extended from its high-water mark to the stream's end, whoever appended
// those events (emit, or ArcadeStore's load). Caller holds s.mu (read or
// write), so s.events cannot change underneath.
func (s *MemStore) taskEventsLocked(taskID string) []Event {
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	s.extendIndexLocked()
	idx := s.timingIdx[taskID]
	out := make([]Event, len(idx))
	for k, i := range idx {
		out[k] = s.events[i]
	}
	return out
}

// conversationEventsLocked is every ConversationArchived and
// ConversationPruned on the stream, in order (D-082): the Archive page's
// source, read without rescanning. Caller holds s.mu.
func (s *MemStore) conversationEventsLocked() []Event {
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	s.extendIndexLocked()
	out := make([]Event, len(s.convIdx))
	for k, i := range s.convIdx {
		out[k] = s.events[i]
	}
	return out
}

// extendIndexLocked brings both indexes to the stream's end. Caller holds
// s.timingMu and s.mu.
func (s *MemStore) extendIndexLocked() {
	if s.timingIdx == nil || len(s.events) < s.timingN {
		s.timingIdx, s.convIdx, s.noticeIdx, s.timingN = map[string][]int{}, nil, nil, 0
		s.noticeLive, s.noticeClear, s.noticeTop = nil, -1, 0
	}
	for i := s.timingN; i < len(s.events); i++ {
		e := s.events[i]
		switch e.Type {
		case TaskPlanned:
			for _, pt := range e.Payload.Tasks {
				s.timingIdx[pt.ID] = append(s.timingIdx[pt.ID], i)
			}
			continue
		case ConversationArchived, ConversationPruned:
			s.convIdx = append(s.convIdx, i)
		case NoticeRaised:
			s.noticeIdx = append(s.noticeIdx, i) // D-128: the bell's index
			s.noticeLive = append(s.noticeLive, i)
			s.noticeTop = max(s.noticeTop, e.Seq)
			continue
		case NoticesCleared:
			if e.Payload.Cleared != nil {
				s.clearNoticesLocked(*e.Payload.Cleared)
				s.noticeClear = i
				s.noticeTop = max(s.noticeTop, e.Payload.Cleared.Upto)
			}
			continue
		case TaskMoved, QuestionAsked, QuestionAnswered:
		default:
			continue
		}
		if e.Payload.Task != "" {
			s.timingIdx[e.Payload.Task] = append(s.timingIdx[e.Payload.Task], i)
		}
	}
	s.timingN = len(s.events)
}

// productTimingsLocked computes every card of one product, keyed by task id.
// Caller holds s.mu.
func (s *MemStore) productTimingsLocked(productID string, now int64) (map[string]CardTiming, map[string][]string) {
	runs := map[string][]TaskRunRecord{}
	for _, r := range s.runs {
		if r.DeskID == productID || r.DeskID == "" {
			runs[r.TaskID] = append(runs[r.TaskID], r)
		}
	}
	mode := runnerMode()
	out := map[string]CardTiming{}
	byWF := map[string][]string{}
	for _, t := range s.tasks {
		if t.DeskID != productID {
			continue
		}
		out[t.ID] = cardTiming(t, s.taskEventsLocked(t.ID), runs[t.ID], now, mode)
		byWF[t.WorkflowID] = append(byWF[t.WorkflowID], t.ID)
	}
	return out, byWF
}

func workflowOf(id string, ids []string, cards map[string]CardTiming, now int64) WorkflowTiming {
	cs := make([]CardTiming, 0, len(ids))
	for _, tid := range ids {
		cs = append(cs, cards[tid])
	}
	return workflowTiming(id, cs, now)
}

// decorateBoardTiming puts each card's summary and each workflow's totals on
// the board. Caller holds s.mu.
func (s *MemStore) decorateBoardTiming(b *Board, productID string, now int64) {
	cards, byWF := s.productTimingsLocked(productID, now)
	for i := range b.Cards {
		if c, ok := cards[b.Cards[i].ID]; ok {
			sum := c.CardTimingSummary
			b.Cards[i].Timing = &sum
		}
	}
	b.Workflows = []WorkflowTiming{}
	ids := make([]string, 0, len(byWF))
	for id := range byWF {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		b.Workflows = append(b.Workflows, workflowOf(id, byWF[id], cards, now))
	}
}

// CardTiming is one card's full history (Store).
func (s *MemStore) CardTiming(ctx context.Context, productID, taskID string) (CardTiming, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var task *TaskRecord
	for i := range s.tasks {
		if s.tasks[i].ID == taskID && s.tasks[i].DeskID == productID {
			task = &s.tasks[i]
		}
	}
	if task == nil {
		return CardTiming{}, ErrNotFound
	}
	now := time.Now().Unix()
	cards, byWF := s.productTimingsLocked(productID, now)
	ct := cards[taskID]
	w := workflowOf(task.WorkflowID, byWF[task.WorkflowID], cards, now)
	ct.Workflow = &w
	return ct, nil
}

// ---------- where the AI turn is (D-153, docs/designs/card-live-timeline.md) ----------

// The states of a card's latest attempt, as the sheet tells them (§2 of the design).
const (
	aiStarting   = "starting"
	aiNone       = "none"
	aiContacting = "contacting"
	aiPending    = "pending"
	aiProcessing = "processing"
	aiLost       = "lost"
	aiFailed     = "failed"
	aiAsked      = "asked"
	aiAnswered   = "answered"
)

// Why an attempt failed, as a closed set. The stored signature is mapped to one of these inside the
// store and never leaves it (SEC-4 of the design's review).
const (
	aiWhyUnsaved  = "unsaved"
	aiWhyNoResult = "no-result"
	aiWhyGateway  = "gateway"
	aiWhySession  = "session"
	aiWhyUnknown  = "unknown-request"
	aiWhyOther    = "other"
)

func aiWhy(signature string) string {
	switch signature {
	case SigTurnUnsaved:
		return aiWhyUnsaved
	case SigHandoffMissing:
		return aiWhyNoResult
	case SigGatewayFailed:
		return aiWhyGateway
	case SigSessionLost:
		return aiWhySession
	case SigRequestLost:
		return aiWhyUnknown
	}
	return aiWhyOther
}

// AIProgress is where a card's latest AI turn is. Like AttemptTiming it is an allowlist: no request
// id, session id, workspace or error text.
type AIProgress struct {
	Status   string // the card's
	State    string
	Attempt  int
	Provider string
	Step     int    // of the provider chain; 0 is the first provider
	Heard    bool   // ai-manager's word on this attempt is in memory
	Last     string // that word: aimPending, aimProcessing or ""
	Why      string // of a failed attempt
	Told     bool   // ai-manager itself said that it failed
	Reasoned bool   // the card says why it is blocked
	Manual   bool   // only the operator starts a card

	HeardAt, StartedAt, EndedAt, AsOf int64
	Waited, Worked                    int64 // seconds; -1 = not known
}

// Finished: nothing moves this card any more, so nothing has to be asked again.
func (p AIProgress) Finished() bool {
	return p.Status == StatusDone || p.Status == StatusCanceled
}

func runOpen(status string, endedAt int64) bool {
	return endedAt == 0 && (status == RunStatusStarted || status == RunStatusRunning)
}

// clockSlack is how far ai-manager's clock may be from GAOS's before its times count as not said.
const clockSlack = 60

// aiProgress is the table of §2: the first case that matches wins.
func aiProgress(t TaskRecord, r *TaskRunRecord, pr TurnProgress, step int, heard bool, now int64, mode string) AIProgress {
	p := AIProgress{Status: t.Status, Reasoned: t.BlockReason != "", Manual: mode == RunnerManual,
		AsOf: now, Waited: -1, Worked: -1}
	working := columnOf(t.Status) == ColWorking
	if r == nil {
		p.State = aiNone
		if working {
			p.State = aiStarting
		}
		return p
	}
	p.Attempt = r.Attempt
	open := runOpen(r.Status, r.EndedAt)
	if working && !open {
		p.State = aiStarting
		return p
	}
	p.Provider, p.Step, p.Heard, p.Last, p.HeardAt = r.Provider, step, heard, pr.Status, pr.HeardAt
	p.StartedAt, p.EndedAt = r.StartedAt, r.EndedAt
	switch {
	case open && !working:
		p.State = aiLost
	case open && !heard:
		p.State = aiContacting
	case open && pr.Status == aimProcessing:
		p.State = aiProcessing
	case open:
		p.State = aiPending
	case r.FailureSignature != "" || r.Status != RunStatusExited:
		p.State, p.Why, p.Told = aiFailed, aiWhy(r.FailureSignature), pr.Failed
	case t.Status == StatusAwaitingInput:
		p.State = aiAsked
	default:
		p.State = aiAnswered
	}

	said := func(at int64) bool {
		return at > 0 && at <= now+clockSlack && at >= r.StartedAt-clockSlack
	}
	span := func(from, to int64) int64 {
		if !said(from) || !said(to) {
			return -1
		}
		return max(0, to-from)
	}
	end := now
	if !open {
		end = r.EndedAt
	}
	switch pr.Status {
	case aimPending:
		if open {
			p.Waited = span(pr.CreatedAt, now)
		}
	case aimProcessing:
		p.Waited, p.Worked = span(pr.CreatedAt, pr.StartedAt), span(pr.StartedAt, end)
	}
	return p
}

// AIProgress is where the card's latest AI turn is (Store). One card, no events.
func (s *MemStore) AIProgress(ctx context.Context, productID, taskID string) (AIProgress, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var task *TaskRecord
	for i := range s.tasks {
		if s.tasks[i].ID == taskID && s.tasks[i].DeskID == productID {
			task = &s.tasks[i]
		}
	}
	if task == nil {
		return AIProgress{}, ErrNotFound
	}
	var last *TaskRunRecord
	for i := range s.runs {
		r := &s.runs[i]
		if r.TaskID == taskID && (r.DeskID == productID || r.DeskID == "") && (last == nil || r.Attempt >= last.Attempt) {
			last = r
		}
	}
	return s.aiProgressLocked(task, last, time.Now().Unix()), nil
}

// aiProgressLocked is aiProgress with ai-manager's word on the card's last attempt. s.mu is held.
func (s *MemStore) aiProgressLocked(task *TaskRecord, last *TaskRunRecord, now int64) AIProgress {
	var pr TurnProgress
	var step int
	var heard bool
	if g, ok := s.adapter.(interface {
		Progress(string) (TurnProgress, int, bool)
	}); ok && last != nil {
		pr, step, heard = g.Progress(last.ID)
	}
	return aiProgress(*task, last, pr, step, heard, now, runnerMode())
}

// ---------- the sheet's view model ----------

// TimingView is the timing sheet (templates/needs.html, timing-modal).
type TimingView struct {
	ProductName, TaskID, TaskTitle, Status string
	Known, Complete                        bool
	Reason                                 string
	Totals                                 []TimingTotal
	Created, Finished, AsOf                string
	Segments                               []TimingRow
	Attempts                               []AttemptRow
	Workflow                               string
	Cost                                   string
	Live                                   *LiveView
	Result                                 *ResultView // a repository card's changed files and pull request (D-155)
	Policy                                 bool        // a policy card: no AI runs on it (D-159)
	OOB                                    bool        // sent by a refresh, not inside the sheet
}

func (v *TimingView) Key() string { return v.Live.Key }

type TimingTotal struct {
	Label, Value string
	Zero         bool
}

type TimingRow struct {
	Status, From, Rule, Entered, EnteredISO, Elapsed string
	Open                                             bool
}

type AttemptRow struct {
	Attempt                                                   int
	Status, Model, Provider, Duration, Finished, Tokens, Cost string
}

func absTime(sec int64) string { return pageTime(sec) }

func usd(v float64) string { return fmt.Sprintf("$%.2f", v) }

func buildTimingView(productName, title string, ct CardTiming) *TimingView {
	v := &TimingView{ProductName: productName, TaskID: ct.TaskID, TaskTitle: title, Status: ct.Status,
		Known: ct.Known, Complete: ct.Complete, Reason: ct.Reason,
		Created: absTime(ct.CreatedAt), Finished: absTime(ct.FinishedAt), AsOf: absTime(ct.AsOf)}
	if ct.Known {
		for _, t := range []struct {
			l string
			s int64
		}{
			{"Lead time", ct.LeadSeconds}, {"With the AI (waiting and working)", ct.AISeconds},
			{"Idle — no AI working on it", ct.IdleSeconds}, {"Waiting on you", ct.WaitingOperatorSeconds},
			{"Queued", ct.QueuedSeconds}, {"Blocked", ct.BlockedSeconds}, {"Backlog", ct.BacklogSeconds},
		} {
			v.Totals = append(v.Totals, TimingTotal{Label: t.l, Value: fmtDur(t.s), Zero: t.s == 0})
		}
	}
	for _, s := range ct.Segments {
		r := TimingRow{Status: s.Status, From: s.From, Rule: s.Rule, Open: s.Open}
		if ct.Known {
			r.Entered, r.EnteredISO, r.Elapsed = pageTime(s.EnteredAt), pageTime(s.EnteredAt), fmtDur(s.Seconds)
		}
		v.Segments = append(v.Segments, r)
	}
	for _, a := range ct.Runs {
		took := fmtDur(a.Seconds)
		if runOpen(a.Status, a.EndedAt) {
			took = "in progress" // the section above counts it; two numbers would disagree
		}
		cost := usd(a.CostUSD) + " " + a.CostBasis
		if a.CostBasis == CostUnavailable || a.CostBasis == "" {
			cost = "unavailable"
		}
		v.Attempts = append(v.Attempts, AttemptRow{Attempt: a.Attempt, Status: a.Status, Model: a.Model,
			Provider: a.Provider, Duration: took, Finished: pageTime(a.EndedAt),
			Tokens: fmt.Sprintf("%d in · %d out", a.TokensIn, a.TokensOut), Cost: cost})
	}
	var parts []string
	if ct.CostMeasuredUSD > 0 {
		parts = append(parts, usd(ct.CostMeasuredUSD)+" measured")
	}
	if ct.CostEstimatedUSD > 0 {
		parts = append(parts, usd(ct.CostEstimatedUSD)+" estimated")
	}
	if ct.CostUnavailable > 0 {
		parts = append(parts, fmt.Sprintf("%d unavailable", ct.CostUnavailable))
	}
	v.Cost = strings.Join(parts, " · ")
	if w := ct.Workflow; w != nil && w.Known {
		v.Workflow = fmt.Sprintf("%s: %d/%d cards done · lead %s · AI %s · idle %s", w.ID, w.Done, w.Cards,
			fmtDur(w.LeadSeconds), fmtDur(w.AISeconds), fmtDur(w.IdleSeconds))
	}
	return v
}

// LiveView is the AI progress section of the sheet, and all of what a refresh sends about it.
type LiveView struct {
	Key           string // names this card's elements, so an answer for another card finds none
	URL           string // "" stops the refreshing
	Every         int    // seconds
	Status        string
	Seen          string // the token the next refresh carries
	Title         string // of the section; "" is AI progress
	Heading, Text string
	Rows          []LiveRow
	Notes         []string
	Last          string
	Quiet         bool // ai-manager has not been heard for a while
	OOB           bool
}

// LiveRow is one step. Mark is done, now, next, failed or unknown.
type LiveRow struct {
	Mark, Words, Time, Label string
	URL                      string // the words' link, "" when there is none
}

// Glyph is the step's sign and Say its meaning in words, for who does not see the sign. An unknown
// step says so in its own words.
func (r LiveRow) Glyph() string {
	return map[string]string{"done": "✓", "now": "●", "next": "○", "failed": "✕", "unknown": "–"}[r.Mark]
}

func (r LiveRow) Say() string {
	return map[string]string{"done": "Done:", "now": "Now:", "next": "Not yet:", "failed": "Failed:"}[r.Mark]
}

// Say is what a screen reader hears when the step changes: words without times.
func (v *LiveView) Say() string {
	for _, r := range v.Rows {
		if r.Mark == "now" {
			return r.Words
		}
	}
	if n := len(v.Rows); n > 0 {
		return v.Rows[n-1].Words
	}
	return v.Text
}

func liveKey(productID, taskID string) string { return shortHash(productID+"/"+taskID, 12) }

// quietAfter is how long without a word from ai-manager is worth telling.
const quietAfter = 30

var aiWhyText = map[string]string{
	aiWhyUnsaved:  "The AI answered, but its session was not saved.",
	aiWhyNoResult: "The AI answered, but without the result GAOS needs.",
	aiWhyGateway:  "ai-manager reported an error for this attempt, or it ran past the time limit.",
	aiWhySession:  "The AI's earlier session is gone.",
	aiWhyUnknown:  "ai-manager does not know this request, so nothing of it runs.",
	aiWhyOther:    "This attempt ended without a result. ai-manager may have refused it, stopped it or never received it.",
}

const aiToldFailed = "ai-manager reported that this attempt failed."

// workerWords is who has the turn, as the timing sheet and the work queue say it.
func workerWords(p AIProgress) string {
	if p.Step > 0 && p.EndedAt == 0 { // the run still names the first provider
		return fmt.Sprintf("backup provider %d", p.Step)
	}
	return p.Provider
}

func buildLiveView(productID, taskID string, p AIProgress) *LiveView {
	v := &LiveView{Key: liveKey(productID, taskID), Status: p.Status, Every: 15,
		Seen: fmt.Sprintf("%s.%d.%s", p.Status, p.Attempt, p.State)}
	if columnOf(p.Status) == ColWorking {
		v.Every = 3
	}
	if !p.Finished() {
		v.URL = timingURL(productID, taskID) + "/live?seen=" + v.Seen
	}
	if p.State == aiNone {
		v.Text = "The AI has not started."
		if p.Status == StatusReady && p.Manual {
			v.Text += " Move the card to Working to start it."
		}
		return v
	}
	if p.State == aiStarting {
		v.Heading = "New attempt"
	} else {
		v.Heading = fmt.Sprintf("Attempt %d", p.Attempt)
		if w := workerWords(p); w != "" {
			v.Heading += " · " + w
		}
	}

	dur := func(sec int64) string {
		if sec < 0 {
			return ""
		}
		return fmtDur(sec)
	}
	add := func(mark, words, when, label string) {
		v.Rows = append(v.Rows, LiveRow{Mark: mark, Words: words, Time: when, Label: label})
	}
	next := func(words ...string) {
		for _, w := range words {
			add("next", w, "", "")
		}
	}
	const wait, work, fin = "Waiting for a free slot", "AI is working", "Finished"
	sent := func() { add("done", "Sent to ai-manager", absTime(p.StartedAt), "") }
	waited := func() { add("done", "Waited for a free slot", dur(p.Waited), "") }
	// ran is what an attempt that ended with an answer went through, as far as it was heard.
	ran := func() {
		if p.Heard {
			waited()
		}
		if p.Last == aimProcessing {
			add("done", "AI worked", dur(p.Worked), "")
		}
	}

	switch p.State {
	case aiStarting:
		add("now", "Starting", "", "")
		next(wait, work, fin)
	case aiContacting:
		add("now", "Contacting ai-manager", "", "")
		next(wait, work, fin)
	case aiPending:
		sent()
		if p.Last == "" {
			add("now", "ai-manager has the task", "", "")
		} else {
			add("now", wait, dur(p.Waited), aimPending)
		}
		next(work, fin)
	case aiProcessing:
		sent()
		waited()
		add("now", work, dur(p.Worked), aimProcessing)
		next(fin)
	case aiLost:
		add("unknown", "Not confirmed: sent to ai-manager", "", "")
		add("failed", "GAOS has no result for this attempt", "", "")
	case aiFailed:
		answered := p.Why == aiWhyUnsaved || p.Why == aiWhyNoResult
		if p.Heard || answered || p.Why == aiWhyGateway || p.Why == aiWhySession {
			sent()
		} else {
			add("unknown", "Not confirmed: sent to ai-manager", "", "")
		}
		switch {
		case answered:
			ran()
		case p.Last == aimProcessing:
			waited()
			add("unknown", "Last seen working", "", "")
		case p.Last == aimPending:
			add("unknown", "Last seen waiting for a free slot", "", "")
		}
		why, label := aiWhyText[p.Why], ""
		switch {
		case answered:
			label = "completed"
		case p.Told && (p.Why == aiWhyGateway || p.Why == aiWhyOther):
			why, label = aiToldFailed, "failed"
		}
		add("failed", why, absTime(p.EndedAt), label)
	case aiAsked:
		sent()
		ran()
		add("done", "The AI asked you a question", absTime(p.EndedAt), "completed")
	case aiAnswered:
		sent()
		ran()
		add("done", "The AI answered", absTime(p.EndedAt), "completed")
		if p.Status == StatusBlocked {
			n := "The card is blocked."
			if p.Reasoned {
				n += " The reason is on the card."
			}
			v.Notes = append(v.Notes, n)
		}
	}
	if p.State == aiPending || p.State == aiProcessing {
		ago := max(0, p.AsOf-p.HeardAt)
		if ago > quietAfter {
			v.Quiet = true
			v.Last = "No update from ai-manager for " + fmtDur(ago) + ". The task may still be running."
		} else {
			v.Last = "Last update from ai-manager " + fmtDur(ago) + " ago"
		}
	}
	return v
}
