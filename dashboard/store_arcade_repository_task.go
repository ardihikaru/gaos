package main

import (
	"context"
	"encoding/json"
	"errors"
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

var errRepositoryClaim = errors.New("the repository issue changed before this operation")

func (s *ArcadeStore) persistRepositoryBatch(ctx context.Context, batch repositoryTaskBatch, event Event, tasks []TaskRecord) error {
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
	if err := s.writeEvent(ctx, tx, event); err != nil {
		return err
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
				s.proj.seq = event.Seq // it may be stored: never use its number again
			}
			return err
		}
	}
	return nil
}

func (s *ArcadeStore) acceptRepositoryBatchLocked(batch repositoryTaskBatch, event Event) {
	m := s.proj
	if m.repositoryBatches == nil {
		m.repositoryBatches = make(map[string]repositoryTaskBatch)
	}
	m.repositoryBatches[batch.ID] = batch
	m.seq = event.Seq
	m.events = append(m.events, event)
	m.live.Publish(event)
	if s.tap != nil {
		s.tap(event)
	}
}
