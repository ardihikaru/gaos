package main

// More than one live turn per product (D-146, amends BR-38; docs/designs/parallel-turns.md).
//
// A light card -- a test planner or a pull-request review -- reads and replies; it delivers no
// code and does not need the product's folder. When a product's limit is above 1 each start of
// one gets a workspace of its own, which no other card ever uses, so there is nothing to clean,
// to share or to remember. Every other card keeps the product's main workspace, one at a time.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxParallelTurns  = 6
	reservationTime   = 60 * time.Minute // how long a waiting card keeps new light cards out
	prepareTimeout    = 60 * time.Second // every provider of one run workspace together
	prepareRetryPause = 10 * time.Minute // the unattended pass, after a preparation failed

	// SessionWorkspace is why a session opens: the card runs in another workspace than the one
	// its last session lives in.
	SessionWorkspace = "workspace"
)

var (
	parallelLogMu   sync.Mutex
	parallelLogSeen = map[string]bool{}
)

// logOnce says one line once per process: the limit is read on every dispatch and every pass.
func logOnce(text string) {
	parallelLogMu.Lock()
	defer parallelLogMu.Unlock()
	if !parallelLogSeen[text] {
		parallelLogSeen[text] = true
		log.Print(text)
	}
}

// parallelLimit is how many turns productID may run at once: GAOS_PARALLEL_TURNS, a comma list of
// product=limit, read on every call. It is 1 unless an operator or the unattended pass starts the
// cards (GAOS_RUNNER=manual), and while forks are let in: a fork's text must not run beside a
// coding turn.
func parallelLimit(productID string) int {
	n := 1
	for _, entry := range strings.Split(os.Getenv("GAOS_PARALLEL_TURNS"), ",") {
		id, value, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if strings.TrimSpace(id) != productID {
			continue
		}
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if !ok || err != nil || v < 1 || v > maxParallelTurns {
			logOnce(fmt.Sprintf("parallel turns: GAOS_PARALLEL_TURNS entry %q is not a limit from 1 to %d; %s runs one turn at a time",
				strings.TrimSpace(entry), maxParallelTurns, productID))
			v = 1
		}
		n = v
	}
	if n == 1 || runnerMode() != RunnerManual {
		return 1
	}
	if prAllowForks() {
		logOnce("parallel turns: every product runs one turn at a time while GAOS_PR_ALLOW_FORKS=1")
		return 1
	}
	return n
}

// isLightRole reports whether a card of role reads and replies without delivering code.
func isLightRole(role string) bool { return role == jobTestPlanner || isPRReviewerRole(role) }

// ---------------------------------------------------------------- the run workspace's id

// bootNonce makes this process's run workspaces its own: after a restart a folder the record
// does not name is never met again.
var bootNonce = func() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}()

const runWorkspaceMark = "-run-"

var runWorkspaceTail = regexp.MustCompile(runWorkspaceMark + `[0-9a-f]{16}$`)

// RunWorkspaceFor is the workspace of one attempt at one light card. The mark is always whole,
// also when a long product id is cut: the worker's cleanup finds these folders by it.
func (a *AIMAdapter) RunWorkspaceFor(productID, runID string) string {
	tail := runWorkspaceMark + shortHash(runID+bootNonce, 16)
	base := workspaceID(a.Tenant, productID, "")
	if len(base)+len(tail) > maxWorkspaceIDLen {
		base = base[:maxWorkspaceIDLen-len(tail)-7] + "-" + shortHash(base, 6)
	}
	return base + tail
}

func isRunWorkspace(id string) bool { return runWorkspaceTail.MatchString(id) }

// lastRunLocked is a task's latest attempt, or nil. Caller holds s.mu.
func (s *MemStore) lastRunLocked(taskID string) *TaskRunRecord {
	var last *TaskRunRecord
	for i := range s.runs {
		if r := &s.runs[i]; r.TaskID == taskID && (last == nil || r.Attempt > last.Attempt) {
			last = r
		}
	}
	return last
}

// placeLocked decides where the attempt runs, after the session is chosen, and returns the run
// workspace it must prepare ("" for the main one) and whether it is one the card resumes in. A
// session stays in the folder that opened it: only an operator's answer resumes one, in place;
// every other light attempt opens a new session in a new workspace. Caller holds s.mu.
func (s *MemStore) placeLocked(pkt *Packet, t *TaskRecord) (runWS string, resumed bool) {
	if t == nil || taskKind(t.Kind) == TaskKindReview || pkt.RepositorySource.Repository != "" {
		return "", false
	}
	last := s.lastRunLocked(t.ID)
	inRun := last != nil && isRunWorkspace(last.Workspace)
	newSession := func() {
		if pkt.SessionID != "" {
			pkt.SessionID, pkt.SessionReason = "", SessionWorkspace
		}
	}
	gw, ok := s.adapter.(WorkspaceGateway)
	if !ok || !isLightRole(t.Role) || parallelLimit(t.DeskID) == 1 {
		if inRun {
			newSession() // the limit was lowered: its last session lives in a run workspace
		}
		return "", false
	}
	if pkt.SessionID != "" && last != nil && s.answerResumesLocked(t.ID, last, time.Now().Unix()) {
		if !inRun {
			return "", false // asked in the main workspace: it resumes there, as a main card
		}
		pkt.WorkspaceID = last.Workspace
		return last.Workspace, true
	}
	newSession()
	pkt.WorkspaceID = gw.RunWorkspaceFor(t.DeskID, pkt.RunID)
	return pkt.WorkspaceID, false
}

// usesMainLocked is placeLocked's answer before a packet exists: whether starting the card would
// use the product's main workspace. Caller holds s.mu.
func (s *MemStore) usesMainLocked(t *TaskRecord) bool {
	if taskKind(t.Kind) == TaskKindReview {
		return false
	}
	if strings.HasPrefix(t.DedupKey, repositoryTaskPrefix) {
		return true // its own checkout, and still a coding turn
	}
	pkt := Packet{RunID: runIDFor(t.ID, s.nextAttemptLocked(t.ID))}
	if ta, ok := s.adapter.(TurnAdapter); ok {
		vendor, model := s.vendorForLocked(t.DeskID, t.Role)
		pkt.SessionID, _ = s.sessionForLocked(t.ID, ta, vendor, model, time.Now().Unix())
	}
	ws, _ := s.placeLocked(&pkt, t)
	return ws == ""
}

// ---------------------------------------------------------------- admission (BR-38)

// start is a card between dispatch's two locked sections, and until its run is recorded.
type start struct {
	token uint64
	main  bool // it uses the product's main workspace
	// D-149: the light worker it was given ("" is the profile), and whether it goes on in the
	// session its last attempt asked its question in.
	worker string
	resume bool
}

// reservation keeps every other card out of a product until the card it names has run.
type reservation struct {
	taskID string
	until  int64
}

// liveInMainLocked reports whether a live card uses the main workspace. It is read from the
// folder and not from the role: a light card may be in main, because the limit was 1 when it
// started or because it resumes an answer there. What is not known counts as main.
func (s *MemStore) liveInMainLocked(t *TaskRecord) bool {
	if st, ok := s.starting[t.ID]; ok {
		return st.main
	}
	if taskKind(t.Kind) == TaskKindReview {
		return false
	}
	last := s.lastRunLocked(t.ID)
	return last == nil || !isRunWorkspace(last.Workspace)
}

// startableLocked reports whether nothing but the product's live turns keeps a card from
// starting: the gates dispatch applies after admission. Caller holds s.mu.
func (s *MemStore) startableLocked(t *TaskRecord) bool {
	if t == nil || t.Status != StatusReady || len(s.unmetDepsLocked(t.ID)) > 0 || !apiContextReady(t) ||
		s.canStartRepositoryTaskLocked(t.DeskID, t.ID) != nil {
		return false
	}
	_, drift := s.blueprintGate(t.DeskID)
	return drift == nil
}

// reservedLocked is the product's reservation while it stands: its card could start if there were
// room, and its time has not passed. Caller holds s.mu.
func (s *MemStore) reservedLocked(productID string) (reservation, bool) {
	r, ok := s.reserved[productID]
	if !ok {
		return r, false
	}
	if autoFixNow() >= r.until || !s.startableLocked(s.taskPtr(r.taskID)) {
		delete(s.reserved, productID)
		return reservation{}, false
	}
	return r, true
}

// admitLocked is BR-38: whether a card may start now beside what its product already runs.
// dispatch asks it twice, before the egress pass and again under the lock that moves the card;
// token names the start, so the second question does not trip over the first. Caller holds s.mu.
func (s *MemStore) admitLocked(productID, taskID string, token uint64, main bool, move string) error {
	t := s.taskPtr(taskID)
	if t == nil || t.DeskID != productID {
		return ErrNotFound
	}
	// The first question leaves the status to dispatch, which asks it after the prerequisites: a
	// card that waits on another is told so, and not only that it is blocked.
	if token != 0 && t.Status != StatusReady {
		return reject(fmt.Sprintf("%s is no longer ready (it is %s)", taskID, t.Status))
	}
	if st, ok := s.starting[taskID]; ok && st.token != token {
		return reject(taskID + " is already being started")
	}
	limit := parallelLimit(productID)
	design := taskKind(t.Kind) == TaskKindReview
	var live []string
	mainLive, designLive := "", false
	for i := range s.tasks {
		o := &s.tasks[i]
		_, starting := s.starting[o.ID]
		if o.DeskID != productID || o.ID == taskID || (!starting && o.Status != StatusDispatched && o.Status != StatusRunning) {
			continue
		}
		live = append(live, o.ID)
		designLive = designLive || taskKind(o.Kind) == TaskKindReview
		if s.liveInMainLocked(o) {
			mainLive = o.ID
		}
	}
	sort.Strings(live)

	// A card an operator started and that must wait goes next: light cards could otherwise take
	// every place as it frees. Not when it waits for another main card only, which light cards
	// do not delay.
	wait := func(why string) error {
		if limit == 1 || move != MoveDispatch || !(design || (main && mainLive == "")) || !s.startableLocked(t) {
			return reject(why)
		}
		if _, taken := s.reservedLocked(productID); !taken {
			if s.reserved == nil {
				s.reserved = map[string]reservation{}
			}
			s.reserved[productID] = reservation{taskID: taskID,
				until: autoFixNow() + int64(reservationTime/time.Second)}
		}
		if r, _ := s.reservedLocked(productID); r.taskID == taskID {
			why += fmt.Sprintf("; %s is next: start it again when a turn ends, no other card starts before it for %d minutes",
				taskID, int(reservationTime/time.Minute))
		}
		return reject(why)
	}
	switch {
	case len(live) > 0 && limit == 1:
		return reject(fmt.Sprintf("%s already has a live turn (%s); one at a time per product (BR-38)", productID, live[0]))
	case len(live) >= limit:
		return wait(fmt.Sprintf("%s already has %d live turns (%s), its limit (BR-38)", productID, len(live), strings.Join(live, ", ")))
	case len(live) > 0 && (design || designLive):
		return wait(taskID + " waits: a design review runs alone (BR-38)")
	case main && mainLive != "":
		return wait(fmt.Sprintf("%s waits for %s: one code-changing turn at a time (BR-38)", taskID, mainLive))
	}
	// Only for a new start: a card already being prepared was here before the reservation.
	if r, ok := s.reservedLocked(productID); ok && token == 0 && limit > 1 && r.taskID != taskID {
		return reject(fmt.Sprintf("%s waits: %s is next (BR-38)", taskID, r.taskID))
	}
	return nil
}

// beginStartLocked claims a card for one dispatch. Caller holds s.mu and has been admitted.
func (s *MemStore) beginStartLocked(taskID string, main bool) uint64 {
	if s.starting == nil {
		s.starting = map[string]start{}
	}
	s.startSeq++
	s.starting[taskID] = start{token: s.startSeq, main: main}
	return s.startSeq
}

// endStart gives the claim up, if it is still this dispatch's.
func (s *MemStore) endStart(taskID string, token uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.starting[taskID].token == token {
		delete(s.starting, taskID)
	}
}

// ---------------------------------------------------------------- preparing a run workspace

// prepareWait is a start that must wait because a provider did not prepare the workspace. The
// card stays READY and the desk is untouched: nothing about the card is wrong.
type prepareWait struct {
	reason string
	cause  error
}

func (e *prepareWait) Error() string        { return e.reason }
func (e *prepareWait) Is(target error) bool { return target == ErrRejected }
func (e *prepareWait) Unwrap() error        { return e.cause }

// errRunWorkspaceGone: the workspace an answer should resume in is no longer on the worker.
var errRunWorkspaceGone = errors.New("the run workspace is gone")

// prepareRunWorkspace makes every provider the turn may reach hold exactly the files. A new
// workspace is written with the sync that refuses one that exists (D-122), except where this
// process already asked for it, so a retry finishes what a failed start began. A resumed one is
// never created again on home, the provider that holds its session: the session went with it. The files are screened by the caller.
func (s *MemStore) prepareRunWorkspace(ctx context.Context, wsID string, files []BlueprintFile, vendors []string, home string) error {
	gw, ok := s.adapter.(WorkspaceGateway)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	for _, v := range vendors {
		key := v + "|" + wsID
		fresh, held := false, false
		if home != "" {
			_, err := gw.WorkspaceDigest(ctx, v, wsID)
			if err != nil && ctx.Err() != nil {
				// No time is left, so this answer is the one that says who did not answer.
				return &prepareWait{fmt.Sprintf("its workspace could not be read on %s; the card stays ready: %v", vendorLabel(v), err), err}
			}
			held = !errors.Is(err, ErrNotProvisioned)
			if !held && v == home {
				return errRunWorkspaceGone
			}
		}
		if !held {
			s.mu.Lock()
			if s.runAsked == nil {
				s.runAsked = map[string]bool{}
			}
			fresh = !s.runAsked[key]
			s.runAsked[key] = true
			s.mu.Unlock()
		}
		_, _, err := s.syncWorkspaceTo(ctx, wsID, files, []string{v}, fresh)
		if err == nil {
			continue
		}
		if errors.Is(err, errForeignWorkspace) {
			s.mu.Lock()
			delete(s.runAsked, key)
			s.mu.Unlock()
		}
		return &prepareWait{fmt.Sprintf("its workspace could not be prepared on %s; the card stays ready: %v", vendorLabel(v), err), err}
	}
	return nil
}

// forgetRunWorkspaceLocked drops the preparation notes of a workspace whose run is recorded.
func (s *MemStore) forgetRunWorkspaceLocked(wsID string) {
	for key := range s.runAsked {
		if strings.HasSuffix(key, "|"+wsID) {
			delete(s.runAsked, key)
		}
	}
}
