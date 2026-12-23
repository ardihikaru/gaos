package main

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

func (s *ArcadeStore) loadRepositoryTasks(ctx context.Context, m *MemStore) error {
	var rows []struct {
		Receipt string `json:"receipt"`
	}
	if err := s.arc.Query(ctx, "SELECT receipt FROM RepositoryTaskBatch WHERE tenantId = :t",
		map[string]any{"t": s.tenant}, &rows); err != nil {
		return err
	}
	m.repositoryBatches = make(map[string]repositoryTaskBatch, len(rows))
	for _, row := range rows {
		var batch repositoryTaskBatch
		if err := json.Unmarshal([]byte(row.Receipt), &batch); err != nil {
			return err
		}
		m.repositoryBatches[batch.ID] = batch
	}
	return nil
}

func (s *ArcadeStore) repositoryBatch(id string) (repositoryTaskBatch, bool) {
	s.proj.mu.RLock()
	defer s.proj.mu.RUnlock()
	b, ok := s.proj.repositoryBatches[id]
	return b.clone(), ok
}

func (s *ArcadeStore) insertRepositoryBatch(ctx context.Context, proposed repositoryTaskBatch, allowed map[string]bool) (repositoryTaskBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drainLocked(ctx) // an issue already created on the forge must not go unrecorded for a queue
	m := s.proj
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.replayAtSeq != liveMode {
		return repositoryTaskBatch{}, reject("Return to live mode before creating tasks.")
	}
	if existing, ok := m.repositoryBatches[proposed.ID]; ok {
		return existing.clone(), nil
	}
	master := m.masterPtr(proposed.Product)
	desk := m.deskIdxByID(proposed.Product)
	if master == nil || desk < 0 {
		return repositoryTaskBatch{}, ErrNotFound
	}
	if master.ReadinessScore() < PlanFloor {
		return repositoryTaskBatch{}, reject("The product is below the planning readiness floor.")
	}
	floor := time.Now().Add(-10 * time.Minute).Unix()
	total, account := len(proposed.Entries), len(proposed.Entries)
	for _, b := range m.repositoryBatches {
		if b.Created >= floor {
			total += len(b.Entries)
			if b.Actor == proposed.Actor {
				account += len(b.Entries)
			}
		}
	}
	if total > 30 || account > 10 {
		return repositoryTaskBatch{}, refuse(429, "repository-task-cap", "Wait before creating more repository tasks.")
	}

	workflow := m.desks[desk].WorkflowID
	if workflow == "" {
		return repositoryTaskBatch{}, reject("The product has no workflow for repository tasks.")
	}
	ordinal := 0
	for _, task := range m.tasks {
		if task.WorkflowID == workflow {
			ordinal = max(ordinal, task.Ordinal+1)
		}
	}
	payload := EventPayload{WorkflowID: workflow, Actor: actorAlias(proposed.Actor)}
	var tasks []TaskRecord
	for i, entry := range proposed.Entries {
		if canonicalRepositoryTarget(*master, allowed, entry.Repository) != entry.Repository {
			return repositoryTaskBatch{}, reject("A selected repository is no longer available.")
		}
		key := repositoryTaskKey(proposed.ID, entry.Repository)
		task := TaskRecord{
			ID: entry.Card, WorkflowID: workflow, DeskID: proposed.Product, Title: proposed.Title,
			Role: "backend", Model: roles["backend"].Model, Status: StatusPending, Kind: TaskKindImplement,
			Priority: 50, Ordinal: ordinal + i, DedupKey: key,
		}
		tasks = append(tasks, task)
		payload.Tasks = append(payload.Tasks, PlannedTask{
			ID: task.ID, Title: task.Title, Role: task.Role, Model: task.Model,
			Priority: task.Priority, Kind: task.Kind, DedupKey: task.DedupKey,
		})
	}
	event := Event{Seq: m.seq + 1, Type: TaskPlanned, DeskID: proposed.Product,
		Text: itoa(len(tasks)) + " repository task(s) created.", Kind: KindKnow, T: m.clock, At: proposed.Created, Payload: payload}
	if err := s.persistRepositoryBatch(ctx, proposed, event, tasks); err != nil {
		return repositoryTaskBatch{}, err
	}
	m.tasks = append(m.tasks, tasks...)
	s.acceptRepositoryBatchLocked(proposed, event)
	return proposed.clone(), nil
}

func (s *ArcadeStore) changeRepositoryEntry(ctx context.Context, id string, index int, from, attempt string, update repositoryTaskEntry, allowed map[string]bool) (repositoryTaskBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drainLocked(ctx) // an issue already created on the forge must not go unrecorded for a queue
	m := s.proj
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.repositoryBatches[id]
	if !ok || index < 0 || index >= len(old.Entries) {
		return repositoryTaskBatch{}, ErrNotFound
	}
	cur := old.Entries[index]
	if cur.State != from || cur.Attempt != attempt {
		return old.clone(), errRepositoryClaim
	}
	if update.State == "claimed" || (update.State == "published" && update.Attempt == cur.Attempt && cur.State == "uncertain") {
		master := m.masterPtr(old.Product)
		if m.replayAtSeq != liveMode || master == nil || canonicalRepositoryTarget(*master, allowed, cur.Repository) != cur.Repository {
			return old.clone(), reject("Live mode and a linked eligible repository are required.")
		}
	}
	next := old.clone()
	next.Entries[index] = update
	event := repositoryIssueEvent(next, update, m.seq+1, m.clock, time.Now().Unix())
	if err := s.persistRepositoryBatch(ctx, next, event, nil); err != nil {
		return old.clone(), err
	}
	s.acceptRepositoryBatchLocked(next, event)
	return next.clone(), nil
}

// repositoryCard is what the pull request of a repository card depends on, read at one moment.
type repositoryCard struct {
	Batch    repositoryTaskBatch
	Index    int
	Entry    repositoryTaskEntry
	Title    string
	Review   bool   // the card is in Review and none of its runs is going on
	Attempt  int    // the latest attempt, 0 when it never ran
	Provider string // the worker of that attempt
	Status   string
	Reviewed bool // the review of the record's verdict reached GitHub (D-156)

	master *Master
}

// allowed reports that the repository is still enabled for the product.
func (c repositoryCard) allowed(set map[string]bool) bool {
	return c.master != nil && c.Entry.State == "published" && canonicalRepositoryTarget(*c.master, set, c.Entry.Repository) != ""
}

func (s *MemStore) repositoryCardLocked(productID, taskID string) (repositoryCard, bool) {
	task := s.taskByIDLocked(taskID)
	if task == nil || task.DeskID != productID {
		return repositoryCard{}, false
	}
	batch, entry, ok := s.repositoryEntryLocked(*task)
	if !ok {
		return repositoryCard{}, false
	}
	c := repositoryCard{Batch: batch.clone(), Entry: entry, Title: batch.Title, Review: task.Status == StatusReview, Status: task.Status, master: s.masterPtr(productID)}
	if entry.PR != nil && entry.PR.Review != nil {
		rt := s.taskByIDLocked(entry.PR.Review.Card)
		c.Reviewed = rt != nil && rt.DeskID == productID && cardPosted(rt)
	}
	for i := range batch.Entries {
		if batch.Entries[i].Card == taskID {
			c.Index = i
		}
	}
	for i := range s.runs {
		if r := &s.runs[i]; r.TaskID == taskID {
			if r.Status == RunStatusStarted || r.Status == RunStatusRunning {
				c.Review = false
			}
			if r.Attempt > c.Attempt {
				c.Attempt, c.Provider = r.Attempt, r.Provider
			}
		}
	}
	return c, true
}

func (s *ArcadeStore) repositoryCard(productID, taskID string) (repositoryCard, bool) {
	s.proj.mu.RLock()
	defer s.proj.mu.RUnlock()
	return s.proj.repositoryCardLocked(productID, taskID)
}

// errRepositoryPRNow says that a condition for the next step does not hold any more.
var errRepositoryPRNow = errors.New("the card or its repository changed")

// enterRepositoryPR stores the step GAOS is about to do on GitHub. held is the claim the record must
// still carry ("" for no record). It refuses unless everything that allows the step holds now, so
// nothing is written to GitHub for a card that moved or a repository that was withdrawn.
func (s *ArcadeStore) enterRepositoryPR(ctx context.Context, c repositoryCard, held string, next repositoryPR, allowed map[string]bool) error {
	return s.writeRepositoryPR(ctx, c, held, next, func(m *MemStore, now repositoryCard) error {
		master := m.masterPtr(now.Batch.Product)
		if m.replayAtSeq != liveMode || master == nil || now.Entry.State != "published" || now.Entry.Issue < 1 ||
			canonicalRepositoryTarget(*master, allowed, now.Entry.Repository) == "" {
			return errRepositoryPRNow
		}
		if afterPull(next.Step) {
			if next.Number < 1 {
				return errRepositoryPRNow
			}
			return nil // the pull request exists; the card may have moved on
		}
		if !now.Review || now.Attempt != next.Attempt {
			return errRepositoryPRNow
		}
		return nil
	})
}

// recordRepositoryPR stores what GitHub did. It needs only the caller's own claim: what exists on
// GitHub is recorded whatever changed meanwhile.
func (s *ArcadeStore) recordRepositoryPR(ctx context.Context, c repositoryCard, next repositoryPR) error {
	return s.writeRepositoryPR(ctx, c, next.Claim, next, nil)
}

func (s *ArcadeStore) writeRepositoryPR(ctx context.Context, c repositoryCard, held string, next repositoryPR, allow func(*MemStore, repositoryCard) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drainLocked(ctx) // as for an issue: what is on the forge must not go unrecorded for a queue
	m := s.proj
	m.mu.Lock()
	defer m.mu.Unlock()
	now, ok := m.repositoryCardLocked(c.Batch.Product, c.Entry.Card)
	if !ok {
		return ErrNotFound
	}
	stored := ""
	if now.Entry.PR != nil {
		stored = now.Entry.PR.Claim
	}
	if stored != held {
		return errRepositoryClaim
	}
	if allow != nil {
		if err := allow(m, now); err != nil {
			return err
		}
	}
	at := time.Now().Unix()
	next.At = at
	// What was learned about the commit meanwhile is not the step's to change.
	next.Review, next.OK, next.Merged = nil, "", nil
	if old := now.Entry.PR; old != nil && old.Commit != "" && old.Commit == next.Commit {
		next.Review, next.OK, next.Merged = old.Review, old.OK, old.Merged
	}
	batch := now.Batch
	batch.Entries[now.Index].PR = &next
	event := repositoryPREvent(batch, c.Entry.Card, next, m.seq+1, m.clock, at)
	if err := s.persistRepositoryBatch(ctx, batch, event, nil); err != nil {
		return err
	}
	s.acceptRepositoryBatchLocked(batch, event)
	return nil
}

// patch says what a change of the record comes to.
type patch int

const (
	patchNothing patch = iota
	patchRecord
	patchDone // the card is finished in the same transaction
)

// patchRepositoryPR changes a card's record under the store's lock, from what is stored now (D-156). It
// writes nothing in a replay. Memory changes only after the database took everything.
func (s *ArcadeStore) patchRepositoryPR(ctx context.Context, c repositoryCard, f func(now repositoryCard, pr *repositoryPR) (patch, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drainLocked(ctx)
	m := s.proj
	m.mu.Lock()
	defer m.mu.Unlock()
	now, ok := m.repositoryCardLocked(c.Batch.Product, c.Entry.Card)
	if !ok {
		return ErrNotFound
	}
	if m.replayAtSeq != liveMode {
		return errRepositoryPRNow
	}
	if now.Entry.PR == nil {
		return nil
	}
	next := *now.Entry.PR
	what, err := f(now, &next)
	if err != nil || what == patchNothing {
		return err
	}
	at := time.Now().Unix()
	next.At = at
	batch := now.Batch
	batch.Entries[now.Index].PR = &next
	events := []Event{repositoryPREvent(batch, c.Entry.Card, next, m.seq+1, m.clock, at)}
	task := m.taskByIDLocked(c.Entry.Card)
	moved := *task
	var tasks []TaskRecord
	if what == patchDone && moveTask(&moved, StatusDone) == nil {
		by := next.Merged.By
		text := task.ID + ": " + RulePRMerged + " (" + task.Status + " → " + StatusDone + ")"
		if by != "" {
			text += " by " + by
		}
		events = append(events, Event{Seq: m.seq + 2, Type: TaskMoved, DeskID: task.DeskID, Text: text, Kind: KindInfo, T: m.clock, At: at,
			Payload: EventPayload{Task: task.ID, Rule: RulePRMerged, Reason: task.Status + "→" + StatusDone, To: StatusDone, Actor: by}})
		tasks = append(tasks, moved)
	}
	if err := s.persistRepositoryEvents(ctx, batch, events, tasks); err != nil {
		return err
	}
	*task = moved
	s.acceptRepositoryBatchLocked(batch, events...)
	return nil
}

// keepVerdict stores what the review of a repository card's pull request came to, before it is posted. The
// same reply, posted again after a restart, keeps its first verdict.
func (s *ArcadeStore) keepVerdict(ctx context.Context, productID, ref, card, reply string, v repoPRVerdict) (stored repoPRVerdict, found bool, err error) {
	c, ok := s.repositoryCardOfPull(productID, ref)
	if !ok {
		return v, false, nil
	}
	v.Reply = markerHash(reply)
	stored = v
	err = s.patchRepositoryPR(ctx, c, func(_ repositoryCard, pr *repositoryPR) (patch, error) {
		if old := pr.Review; old != nil && old.Card == card && old.Reply == v.Reply {
			stored = *old
			return patchNothing, nil
		}
		if v.Verdict == verdictClean {
			for _, f := range pr.Files {
				if f.Mode {
					v.Verdict = verdictPartial
				}
			}
		}
		stored = v
		pr.Review = &v
		return patchRecord, nil
	})
	return stored, true, err
}

// repositoryCardOfPull finds the repository card whose pull request this is.
func (s *ArcadeStore) repositoryCardOfPull(productID, ref string) (repositoryCard, bool) {
	m := s.proj
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, b := range m.repositoryBatches {
		if b.Product != productID {
			continue
		}
		for _, e := range b.Entries {
			if e.PR != nil && e.PR.Number > 0 && strings.EqualFold(aiPRRef(e.Repository, e.PR.Number), ref) {
				return m.repositoryCardLocked(productID, e.Card)
			}
		}
	}
	return repositoryCard{}, false
}

// watchedRepositoryCards are the cards whose pull request the watch reads: open ones of a card in Review,
// and a merge that was interrupted. Never a record that a click is working on, and none in a replay.
func (s *ArcadeStore) watchedRepositoryCards(now int64) []repositoryCard {
	m := s.proj
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.replayAtSeq != liveMode {
		return nil
	}
	var out []repositoryCard
	for _, b := range m.repositoryBatches {
		for _, e := range b.Entries {
			if e.PR == nil || e.PR.Number < 1 || e.PR.Merged != nil || e.PR.busy(now) {
				continue
			}
			if c, ok := m.repositoryCardLocked(b.Product, e.Card); ok && (c.Status == StatusReview || e.PR.Step == stepMerge || e.PR.MergeBy != "") {
				out = append(out, c)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Entry.Card < out[j].Entry.Card })
	return out
}

// mergeOKLocked are a product's cards in Merge OK (D-156): in Review with no run going on, and with a clean
// review of the commit that holds the latest attempt's files. Caller holds s.mu.
func (s *MemStore) mergeOKLocked(productID string) map[string]bool {
	var out map[string]bool
	for _, b := range s.repositoryBatches {
		if b.Product != productID {
			continue
		}
		for _, e := range b.Entries {
			if e.PR == nil || e.PR.OK == "" || e.PR.OK != e.PR.Commit || e.PR.Merged != nil {
				continue
			}
			if c, ok := s.repositoryCardLocked(productID, e.Card); ok && c.Review && c.Attempt == e.PR.Attempt {
				if out == nil {
					out = map[string]bool{}
				}
				out[e.Card] = true
			}
		}
	}
	return out
}

// mergingLocked reports that the card's pull request is being merged now. Caller holds s.mu.
func (s *MemStore) mergingLocked(t TaskRecord) bool {
	_, e, ok := s.repositoryEntryLocked(t)
	return ok && e.PR != nil && e.PR.Step == stepMerge && e.PR.busy(time.Now().Unix())
}

var errRepositoryClaim = errors.New("the repository issue changed before this operation")

func (s *ArcadeStore) persistRepositoryBatch(ctx context.Context, batch repositoryTaskBatch, event Event, tasks []TaskRecord) error {
	return s.persistRepositoryEvents(ctx, batch, []Event{event}, tasks)
}

func (s *ArcadeStore) persistRepositoryEvents(ctx context.Context, batch repositoryTaskBatch, events []Event, tasks []TaskRecord) error {
	if len(s.waiting) > 0 {
		return errWaiting // never ahead of the queue
	}
	tx, err := s.arc.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackBudget)
		defer cancel()
		tx.Rollback(cleanup)
	}()
	receipt, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if err := s.writeTaskRecord(ctx, tx, task); err != nil {
			return err
		}
	}
	if err := s.upsert(ctx, tx, "RepositoryTaskBatch", batch.ID, map[string]any{
		"actor": batch.Actor, "created": batch.Created, "receipt": string(receipt),
	}); err != nil {
		return err
	}
	for _, event := range events {
		if err := s.writeEvent(ctx, tx, event); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		// GitHub writes may only follow a verified durable claim. A missing
		// acknowledgement is resolved here without re-running the transaction.
		check, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackBudget)
		defer cancel()
		var rows []struct {
			Receipt string `json:"receipt"`
		}
		if qerr := s.arc.Query(check, "SELECT receipt FROM RepositoryTaskBatch WHERE tenantId = :t AND id = :id",
			map[string]any{"t": s.tenant, "id": batch.ID}, &rows); qerr != nil || len(rows) != 1 || rows[0].Receipt != string(receipt) {
			if classifyWrite(err) == writeOutage && qerr != nil {
				s.proj.seq = events[len(events)-1].Seq // it may be stored: never use its number again
			}
			return err
		}
	}
	return nil
}

func (s *ArcadeStore) acceptRepositoryBatchLocked(batch repositoryTaskBatch, events ...Event) {
	m := s.proj
	if m.repositoryBatches == nil {
		m.repositoryBatches = make(map[string]repositoryTaskBatch)
	}
	m.repositoryBatches[batch.ID] = batch
	for _, event := range events {
		m.seq = event.Seq
		m.events = append(m.events, event)
		m.live.Publish(event)
		if s.tap != nil {
			s.tap(event)
		}
	}
}
