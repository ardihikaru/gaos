package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// A write that meets an outage waits here and is tried again (D-145,
// docs/designs/persist-retry.md). The projection has already changed when a
// write fails, so dropping the write is what loses an operator's work.

const (
	waitingMax     = 2000            // mutations are refused past this; background writes still queue
	waitingStrikes = 10              // proved failures before a write is set aside
	waitingLate    = 2 * time.Minute // /healthz answers 503 when the oldest write is older
	closeBudget    = 8 * time.Second // the last drain at shutdown
)

// Vars so a test can shorten them.
var (
	waitingTick      = 5 * time.Second
	waitingTryBudget = 10 * time.Second // times the number of tries, at most waitingTryMax
	waitingTryMax    = 60 * time.Second
)

// errWaiting: the change is in the projection and in the queue, not in the graph.
var errWaiting = errors.New("the database is not answering, so this could not be recorded; try again in a moment")

type waitingWrite struct {
	r       Result
	at      time.Time
	tries   int // attempts so far; sizes the budget of the next one
	strikes int // answers against it while the database took another write
}

type writeClass int

const (
	writeOutage  writeClass = iota // try again
	writeRefused                   // the database will never take it
	writeBroken                    // it could not even be sent
)

// refusedExceptions are the answers about the content of a write. The status
// cannot be used: on 26.7.2 a validation error, an SQL error, an expired
// transaction and a missing database all answer 500. An unknown name is an
// outage, because taking an outage for a refusal destroys data.
var refusedExceptions = []string{"DuplicatedKeyException", "ValidationException", "SchemaException",
	"CommandSQLParsingException", "CommandParsingException", "IllegalArgumentException"}

func classifyWrite(err error) writeClass {
	var ae *ArcadeError
	if errors.As(err, &ae) {
		for _, x := range refusedExceptions {
			if strings.Contains(ae.Exception, x) {
				return writeRefused
			}
		}
		return writeOutage
	}
	var ut *json.UnsupportedTypeError
	var uv *json.UnsupportedValueError
	var me *json.MarshalerError
	if errors.As(err, &ut) || errors.As(err, &uv) || errors.As(err, &me) {
		return writeBroken
	}
	return writeOutage
}

// persist writes r, or queues it behind the writes that already wait and
// returns errWaiting. mu is held.
func (s *ArcadeStore) persist(ctx context.Context, r Result) error {
	if isZeroResult(r) {
		return nil
	}
	if len(s.waiting) > 0 {
		s.enqueue(r)
		return errWaiting
	}
	err := s.writeResult(ctx, r)
	if err != nil && classifyWrite(err) == writeOutage {
		log.Printf("the database did not take a write (%v); it is kept and tried again", err)
		s.enqueue(r)
		return errWaiting
	}
	return err
}

// enqueue keeps the fact that r carries a floor, not the floor: writeResult
// reads the live desks when its turn comes. mu is held.
func (s *ArcadeStore) enqueue(r Result) {
	if r.Floor.Desks != nil {
		r.Floor = Floor{Desks: []Desk{}}
	}
	s.waiting = append(s.waiting, waitingWrite{r: r, at: time.Now()})
	s.publishWaiting()
}

func (s *ArcadeStore) publishWaiting() {
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	s.waitN = len(s.waiting)
	s.waitSince = time.Time{}
	if s.waitN > 0 {
		s.waitSince = s.waiting[0].at
	}
}

// Waiting is how many writes wait, since when the oldest does, and how many
// were set aside since the start. It never takes mu, which is held during I/O.
func (s *ArcadeStore) Waiting() (n int, since time.Time, rejected int) {
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	return s.waitN, s.waitSince, s.waitRejected
}

// waitingReader is the part of the store /healthz and the page ask. Not on
// Store: a MemStore never waits.
type waitingReader interface {
	Waiting() (n int, since time.Time, rejected int)
}

// unlessWaiting turns errWaiting into success: the change is made and will be written.
func unlessWaiting(err error) error {
	if errors.Is(err, errWaiting) {
		return nil
	}
	return err
}

// mutateDurable is mutate for a caller that acts outside GAOS on success: it
// succeeds only when the graph holds the change. While something already waits
// it changes nothing.
func (s *ArcadeStore) mutateDurable(ctx context.Context, apply func() (Result, error)) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.waiting) > 0 {
		return Result{}, errWaiting
	}
	r, err := apply()
	if err != nil {
		return Result{}, err
	}
	if err := s.persist(ctx, r); err != nil {
		return Result{}, err
	}
	return r, nil
}

type durableKey struct{}

// durably marks a call whose success is permission to act outside GAOS, for a
// method that other callers use to record what they already did (UpsertFixPR).
func durably(ctx context.Context) context.Context {
	return context.WithValue(ctx, durableKey{}, true)
}

// setAside records a write that will never be stored.
func (s *ArcadeStore) setAside(r Result, err error) {
	s.waitMu.Lock()
	s.waitRejected++
	s.waitMu.Unlock()
	var evs []string
	for _, e := range r.NewEvents {
		evs = append(evs, fmt.Sprintf("%d %s %s %q", e.Seq, e.Type, e.DeskID, e.Text))
	}
	log.Printf("a write was set aside, the database refuses it: %v; events: %s", err, strings.Join(evs, "; "))
}

// retryWaiting writes the queue whenever the database answers, until ctx ends.
func (s *ArcadeStore) retryWaiting(ctx context.Context) {
	tk := time.NewTicker(waitingTick)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		if n, _, _ := s.Waiting(); n == 0 {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, err := s.arc.Probe(pctx)
		cancel()
		if err != nil {
			continue
		}
		for ctx.Err() == nil && s.tryHead(ctx) {
		}
	}
}

// tryHead takes the lock for one attempt, and reports whether to go on.
func (s *ArcadeStore) tryHead(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tryHeadLocked(ctx)
}

func (s *ArcadeStore) tryHeadLocked(ctx context.Context) bool {
	if len(s.waiting) == 0 {
		return false
	}
	h := &s.waiting[0]
	h.tries++
	ctx, cancel := context.WithTimeout(ctx, min(waitingTryBudget*time.Duration(h.tries), waitingTryMax))
	defer cancel()

	var err error
	if h.tries > 1 && h.r.Floor.Desks != nil {
		s.batch = &writeBatch{seen: map[string]bool{}}
		defer func() { s.batch = nil }()
		err = s.writeBacklog(ctx)
	}
	if err == nil {
		err = s.writeResult(ctx, h.r)
	}
	if err == nil {
		s.dropHead()
		return len(s.waiting) > 0
	}
	if classifyWrite(err) != writeOutage {
		// Refused. When an earlier try landed and only its reply was lost, this
		// one met its own events on the unique (tenantId, seq) index.
		landed, lerr := s.landed(ctx, h.r.NewEvents)
		if lerr != nil {
			return false
		}
		if landed {
			s.tapEvents(h.r.NewEvents)
		} else {
			s.setAside(h.r, err)
		}
		s.dropHead()
		return len(s.waiting) > 0
	}

	// A line that drops says nothing about the write, however often it does: a
	// long transaction can meet every cut that the short canary misses. Only an
	// answer counts, and not one that a stall between two statements causes.
	var ae *ArcadeError
	if errors.As(err, &ae) && ae.Op != "begin" && !strings.Contains(ae.Exception, "TransactionException") &&
		!strings.Contains(ae.Exception, "ConcurrentModificationException") && s.canary(ctx) {
		h.strikes++
		log.Printf("the database refuses a waiting write but takes others (%d of %d): %v (%s)",
			h.strikes, waitingStrikes, err, ae.Exception)
		if h.strikes >= waitingStrikes {
			s.setAside(h.r, err)
			s.dropHead()
			return len(s.waiting) > 0
		}
	}
	return false
}

// What one transaction of writeBacklog holds at most.
const (
	batchRecords = 25
	batchBytes   = 1 << 20
)

// writeBatch limits what writeDesk, writeTasks and writeRuns write in one transaction. A nil batch has no limit.
type writeBatch struct {
	seen    map[string]bool // over all transactions of one try: each record is hashed and written once
	limited bool
	n, size int
	more    bool // records were left for the next transaction
}

// skip says whether this transaction leaves a record alone. It comes before the record is hashed:
// a backlog can hold hundreds of megabytes, and every transaction walks all of it.
func (b *writeBatch) skip(key string) bool {
	switch {
	case b == nil:
		return false
	case b.seen[key]:
		return true
	case b.limited && (b.n >= batchRecords || b.size >= batchBytes):
		b.more = true
		return true
	}
	b.seen[key] = true
	return false
}

func (b *writeBatch) add(size int) {
	if b != nil {
		b.n++
		b.size += size
	}
}

// writeBacklog stores the desks, cards, packets, documents and runs the graph does not hold yet, in small
// transactions and in that order. While writes wait these pile up, and writeResult would send all of them in one
// transaction: past some size that one can never finish, so the queue would stand still for ever.
// What a transaction stored stays stored when a later one fails. mu is held.
func (s *ArcadeStore) writeBacklog(ctx context.Context) error {
	s.batch.limited = true
	defer func() { s.batch.limited = false }()
	desks := s.proj.liveDesks()
	for {
		s.batch.n, s.batch.size, s.batch.more = 0, 0, false
		if err := s.writeBacklogOnce(ctx, desks); err != nil {
			return err
		}
		if !s.batch.more {
			return nil
		}
	}
}

func (s *ArcadeStore) writeBacklogOnce(ctx context.Context, desks []Desk) error {
	tx, err := s.arc.Begin(ctx)
	if err != nil {
		return err
	}
	s.beginStage()
	defer func() {
		s.staged = nil
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackBudget)
		defer cancel()
		tx.Rollback(rctx)
	}()
	for _, d := range desks { // the order of writeResult: an edge needs both its ends
		if err := s.writeDesk(ctx, tx, d); err != nil {
			return err
		}
		if err := s.writeTasks(ctx, tx, d.ID); err != nil {
			return err
		}
		if err := s.writeRuns(ctx, tx, d.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		s.forgetStaged()
		return err
	}
	s.commitStage()
	return nil
}

// forgetStaged is for a commit that failed: it may have landed, so what the graph holds under these
// keys is not known, and the next write of each record must not be skipped.
func (s *ArcadeStore) forgetStaged() {
	for k := range s.staged {
		delete(s.written, k)
	}
}

// drainLocked tries the queue now. mu is held, the projection's lock is not.
func (s *ArcadeStore) drainLocked(ctx context.Context) {
	for ctx.Err() == nil && s.tryHeadLocked(ctx) {
	}
}

func (s *ArcadeStore) dropHead() {
	s.waiting[0] = waitingWrite{}
	s.waiting = s.waiting[1:]
	if len(s.waiting) == 0 {
		s.waiting = nil
		log.Printf("every waiting write is stored or set aside")
	}
	s.publishWaiting()
}

// landed reports whether the graph already holds these events. One is enough:
// a transaction stores all of them or none. The number alone is not proof, so
// the event under it is compared.
func (s *ArcadeStore) landed(ctx context.Context, evs []Event) (bool, error) {
	if len(evs) == 0 {
		return false, nil
	}
	e := evs[0]
	var rows []struct {
		Type     string           `json:"type"`
		EntityID string           `json:"entityId"`
		Payload  eventPayloadWire `json:"payload"`
	}
	if err := s.arc.Query(ctx, `SELECT type, entityId, payload FROM Event WHERE tenantId = :t AND seq = :seq`,
		map[string]any{"t": s.tenant, "seq": e.Seq}, &rows); err != nil {
		return false, err
	}
	return len(rows) == 1 && rows[0].Type == string(e.Type) && rows[0].EntityID == e.DeskID &&
		rows[0].Payload.Text == e.Text && rows[0].Payload.At == e.At, nil
}

// canary reports whether the database takes a write right now: a full disk or a
// lost permission fails it as well, and then no waiting write is to blame.
func (s *ArcadeStore) canary(ctx context.Context) bool {
	tx, err := s.arc.Begin(ctx)
	if err != nil {
		return false
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackBudget)
		defer cancel()
		tx.Rollback(rctx)
	}()
	var rows []struct {
		Count int `json:"count"`
	}
	if err := tx.Command(ctx, `UPDATE Agent SET updatedAt = sysdate() WHERE tenantId = :t AND id = :id`,
		map[string]any{"t": s.tenant, "id": agents[0].ID}, &rows); err != nil || len(rows) != 1 || rows[0].Count != 1 {
		return false
	}
	return tx.Commit(ctx) == nil
}

// tapEvents hands stored events to the commit feed. mu is held.
func (s *ArcadeStore) tapEvents(evs []Event) {
	if s.tap == nil {
		return
	}
	for _, e := range evs {
		s.tap(e)
	}
}

// Close tries the queue once more. Call it when nothing serves requests any more.
func (s *ArcadeStore) Close(ctx context.Context) {
	for !s.mu.TryLock() {
		select {
		case <-ctx.Done():
			n, _, _ := s.Waiting()
			log.Printf("stopping while a write is under way; %d more waited", n)
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	defer s.mu.Unlock()
	if len(s.waiting) == 0 {
		return
	}
	s.drainLocked(ctx)
	log.Printf("stopping with %d write(s) not stored", len(s.waiting))
}

// commitOutcomeLocked settles a failed commit of a transaction that carried evs
// and that the projection has not seen yet: nil when it landed after all. While
// that cannot be known the numbers are skipped, because the next event must not
// reuse one the graph may hold. mu and the projection's lock are held.
func (s *ArcadeStore) commitOutcomeLocked(ctx context.Context, evs []Event, err error) error {
	if classifyWrite(err) != writeOutage || len(evs) == 0 {
		return err
	}
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackBudget)
	defer cancel()
	landed, lerr := s.landed(check, evs)
	switch {
	case landed:
		return nil
	case lerr != nil:
		s.proj.seq = evs[len(evs)-1].Seq
	}
	return err
}
