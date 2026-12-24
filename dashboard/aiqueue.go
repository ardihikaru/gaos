package main

// The AI work queue of the Pull requests page (D-172, docs/designs/ai-work-queue.md): which reviews and
// unit-test cards an AI works on now, on which worker, what waits, and how the last ones ended.

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The three parts of the queue, in the order they are shown.
const (
	queueWorking = iota
	queueWaiting
	queueFinished
)

// What a waiting card waits for.
const (
	queueWaitWorker = "Waiting for a worker"
	queueWaitCap    = "Daily limit of unattended starts reached"
	queueWaitRead   = "GAOS reads the pull request first"
	queueWaitPerson = "Ready, a person starts it"
	queueWaitAIOff  = "AI manager is off"
	queueWaitRunner = "The runner is off"
)

const (
	queueFinishedFor  = 3600 // seconds a finished turn stays in the queue
	queueFinishedRows = 5
	queueWaitingRows  = 5
)

// AIQueue is the AI work on pull requests. Items are ordered by part, and inside a part as shown.
type AIQueue struct {
	Workers []AIWorker
	Items   []AIQueueItem
}

// AIWorker is a light worker and its places, which every product shares.
type AIWorker struct {
	Name         string
	Used, Places int
	Resting      bool
}

// AIQueueItem is one card of the queue.
type AIQueueItem struct {
	ProductID, TaskID, Key, Title string
	Part                          int
	Wait                          string // of a waiting card
	Worker                        string // the light worker a card that is being started was given
	Since                         int64  // unix; 0 = not known
	Progress                      AIProgress
	Posted                        bool // its review reached the forge
	Attention                     bool // a person must look at it
}

// queueCard says whether a card is AI work on one pull request. QA jobs carry a pull request too, and
// run without an AI.
func queueCard(t *TaskRecord) bool {
	if prCardRef(t) == "" {
		return false
	}
	_, review := reviewRound(t)
	return review || keyJob(t.DedupKey) == prJobUnitTest
}

// AIQueue is built under one read lock. It writes nothing.
func (s *MemStore) AIQueue(ctx context.Context, productIDs []string) (AIQueue, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now().Unix()
	var q AIQueue

	var cards []*TaskRecord
	for i := range s.tasks {
		if t := &s.tasks[i]; slices.Contains(productIDs, t.DeskID) && queueCard(t) {
			cards = append(cards, t)
		}
	}
	last := make(map[string]*TaskRunRecord, len(cards))
	for _, t := range cards {
		last[t.ID] = nil
	}
	for i := range s.runs {
		r := &s.runs[i]
		if l, ok := last[r.TaskID]; ok && (l == nil || r.Attempt >= l.Attempt) {
			last[r.TaskID] = r
		}
	}

	var waiting []*TaskRecord
	for _, t := range cards {
		it := AIQueueItem{ProductID: t.DeskID, TaskID: t.ID, Key: t.DedupKey, Title: t.Title}
		st, starting := s.starting[t.ID]
		switch {
		case starting:
			it.Worker, it.Progress = st.worker, AIProgress{Status: t.Status, State: aiStarting}
		case t.Status == StatusDispatched || t.Status == StatusRunning:
			it.Progress = s.aiProgressLocked(t, last[t.ID], now)
			it.Since = it.Progress.StartedAt
		case t.Status == StatusReady:
			it.Part, it.Wait = queueWaiting, s.queueWaitLocked(t)
			waiting = append(waiting, t)
		default:
			r := last[t.ID]
			if r == nil {
				continue
			}
			end := r.EndedAt
			if end == 0 { // the card left Working and its run never ended: no result
				end = s.lastChangesLocked([]*TaskRecord{t})[t.ID].At
			}
			if now-end >= queueFinishedFor {
				continue
			}
			it.Part, it.Progress, it.Since = queueFinished, s.aiProgressLocked(t, r, now), end
			_, review := reviewRound(t)
			it.Posted = review && cardPosted(t)
			it.Attention = t.Status == StatusBlocked || (t.Status == StatusReview && t.BlockReason == RuleSecretHeld) || heldForPerson(t)
		}
		q.Items = append(q.Items, it)
	}
	changed := s.lastChangesLocked(waiting)
	for i := range q.Items {
		if it := &q.Items[i]; it.Part == queueWaiting {
			it.Since = changed[it.TaskID].At
		}
	}
	slices.SortStableFunc(q.Items, func(a, b AIQueueItem) int {
		if a.Part != b.Part {
			return a.Part - b.Part
		}
		if a.Part == queueFinished {
			return cmp.Or(cmp.Compare(b.Since, a.Since), cmp.Compare(a.TaskID, b.TaskID))
		}
		return cmp.Or(cmp.Compare(sinceOrLast(a.Since), sinceOrLast(b.Since)), cmp.Compare(a.TaskID, b.TaskID))
	})

	var use map[string]int
	for _, id := range productIDs {
		pool, _ := s.lightPoolLocked(id)
		for _, w := range pool {
			if slices.ContainsFunc(q.Workers, func(o AIWorker) bool { return o.Name == w.Name }) {
				continue
			}
			if use == nil {
				use, _ = s.lightUseLocked()
			}
			q.Workers = append(q.Workers, AIWorker{Name: w.Name, Used: use[w.Name], Places: w.Places, Resting: s.restingLocked(w.Name)})
		}
	}
	return q, nil
}

// sinceOrLast puts a time that is not known after every other.
func sinceOrLast(at int64) int64 {
	if at == 0 {
		return 1 << 62
	}
	return at
}

// queueWaitLocked is what a ready card waits for. s.mu is held.
func (s *MemStore) queueWaitLocked(t *TaskRecord) string {
	switch {
	case !s.aiEnabled():
		return queueWaitAIOff
	case !runnerMaySpend():
		return queueWaitRunner
	case runnerMode() != RunnerManual:
		if labelsAllowDispatch(t.Labels) && t.BlockReason != BlockEgress && !s.unitCreatorHoldsLocked(t) {
			return queueWaitWorker
		}
		return queueWaitPerson
	}
	err := s.apiClaimLocked(t.DeskID, t, false)
	switch {
	case err == nil:
		return queueWaitWorker
	case strings.HasPrefix(err.Error(), unattendedCap):
		return queueWaitCap
	case strings.HasSuffix(err.Error(), contextNotBuilt):
		return queueWaitRead
	}
	return queueWaitPerson
}

// ---------------------------------------------------------------- the page

// QueueView is the block (templates/backoffice.html, prs-queue).
type QueueView struct {
	PollURL, Counts string
	OOB, Failed     bool
	Workers         []AIWorker
	Products        []QueueProduct
}

type QueueProduct struct {
	Name, Counts string
	Rows         []QueueRow // working and waiting
	More         int        // waiting cards that are not shown
	Ended        []QueueRow
}

type QueueRow struct {
	CardID, Ref, What, Title string
	State, Now               string // State is the chip's class
	Worker, Time, TimeTitle  string
	TimingHref               string
}

// handlePRQueue is GET /ui/bo/prs/queue (D-172): the block alone, out of band.
func (s *server) handlePRQueue(w http.ResponseWriter, r *http.Request) {
	if !s.requireBO(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	v := s.queueView(r.Context(), r.URL.Query().Get("product"))
	v.OOB = true
	s.rend.Render(w, http.StatusOK, "prs-queue", v)
}

// queueView is the block of one product, or of all when only names none.
func (s *server) queueView(ctx context.Context, only string) *QueueView {
	v := &QueueView{PollURL: "ui/bo/prs/queue"}
	products, err := s.store.Products(ctx)
	var ids []string
	if slices.ContainsFunc(products, func(p Product) bool { return p.ID == only }) {
		products = slices.DeleteFunc(slices.Clone(products), func(p Product) bool { return p.ID != only })
		v.PollURL = "ui/bo/prs/queue?product=" + url.QueryEscape(only)
	}
	for _, p := range products {
		ids = append(ids, p.ID)
	}
	var q AIQueue
	if err == nil {
		q, err = s.store.AIQueue(ctx, ids)
	}
	if err != nil {
		log.Printf("ai work queue: %v", err)
		v.Failed = true
		return v
	}
	for _, w := range q.Workers {
		w.Name = afLine(w.Name, 80)
		v.Workers = append(v.Workers, w)
	}
	now := time.Now().Unix()
	var all [2]int
	for _, p := range products {
		qp := QueueProduct{Name: p.Name}
		var n [3]int
		for _, it := range q.Items {
			if it.ProductID != p.ID {
				continue
			}
			n[it.Part]++
			switch {
			case it.Part == queueWaiting && n[it.Part] > queueWaitingRows:
				qp.More++
			case it.Part == queueFinished:
				if n[it.Part] <= queueFinishedRows {
					qp.Ended = append(qp.Ended, queueRow(it, now))
				}
			default:
				qp.Rows = append(qp.Rows, queueRow(it, now))
			}
		}
		if len(qp.Rows)+len(qp.Ended) == 0 {
			continue
		}
		qp.Counts = queueCounts(n[queueWorking], n[queueWaiting])
		all[0], all[1] = all[0]+n[queueWorking], all[1]+n[queueWaiting]
		v.Products = append(v.Products, qp)
	}
	if len(v.Products) > 1 { // one product says it itself
		v.Counts = queueCounts(all[0], all[1])
	}
	return v
}

func queueCounts(working, waiting int) string {
	return fmt.Sprintf("%d working, %d waiting", working, waiting)
}

func queueRow(it AIQueueItem, now int64) QueueRow {
	r := QueueRow{CardID: it.TaskID, Title: afLine(it.Title, 200), What: queueWhat(it.Key),
		Worker: afLine(cmp.Or(workerWords(it.Progress), it.Worker), 80), TimingHref: timingURL(it.ProductID, it.TaskID)}
	if owner, repo, n, ok := prKeyParts(it.Key); ok {
		r.Ref = afLine(aiPRRef(owner+"/"+repo, n), 160)
	}
	r.State, r.Now = queueNow(it)
	switch {
	case it.Since == 0:
	case it.Part == queueFinished:
		if from := it.Progress.StartedAt; from > 0 {
			r.Time, r.TimeTitle = fmtDur(it.Since-from), "The turn took this long and ended "+absTime(it.Since)
		}
	case it.Part == queueWaiting:
		r.Time, r.TimeTitle = fmtDur(now-it.Since), "Unchanged since "+absTime(it.Since)
	default:
		r.Time, r.TimeTitle = fmtDur(now-it.Since), "Sent "+absTime(it.Since)
	}
	return r
}

// queueNow is the card's chip: its class and its words (design §2).
func queueNow(it AIQueueItem) (class, words string) {
	switch it.Part {
	case queueWaiting:
		if it.Wait == queueWaitWorker {
			return "preparing", it.Wait
		}
		return "ready", it.Wait
	case queueWorking:
		switch p := it.Progress; {
		case p.State == aiContacting:
			return "draft", "Contacting ai-manager"
		case p.State == aiPending && p.Last == "":
			return "draft", "Sent to ai-manager"
		case p.State == aiPending:
			return "draft", "Waiting for a free slot"
		case p.State == aiProcessing:
			return "draft", "AI is working"
		}
		return "draft", "Starting"
	}
	switch p := it.Progress; {
	case p.State == aiFailed: // before Posted: a card that runs again keeps the reason of its last post
		return "failed", "Failed"
	case p.State == aiLost:
		return "failed", "No result"
	case p.State == aiAsked:
		return "ready", "Asked a question"
	case it.Posted && p.Status != StatusFailed:
		return "merged", "Review posted"
	case p.Status == StatusFailed:
		return "failed", "Answered, then the card failed"
	case it.Attention:
		return "ready", "Answered, a person looks at it"
	}
	return "merged", "Answered"
}

// queueWhat is the kind of work a card's key names.
func queueWhat(key string) string {
	switch job := keyJob(key); job {
	case prJobReviewer:
		return "Review"
	case prJobReviewerMerged:
		return "Review at merge"
	case prJobUnitTest:
		return "Unit tests"
	default:
		if n, err := strconv.Atoi(strings.TrimPrefix(job, prJobReviewer+"-r")); err == nil {
			return fmt.Sprintf("Re-review %d", n-1)
		}
		return "Review"
	}
}
