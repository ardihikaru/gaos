package main

// Light cards on workers of their own (D-149, amends D-146; docs/designs/light-worker-pool.md).
//
// The operator names gateway providers that run light cards only, each with a number of places.
// A light card takes the freest one, and the product's own profile when none is free. A worker
// that does not do what it was asked rests, and the card goes elsewhere: machines that are
// switched off every day are normal here, not an error to clear.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxLightWorkers = maxParallelTurns - 1 // the limit is 6 and a main card needs a place
	profilePlaces   = 1                    // light turns on the profile's own providers, when not listed

	restDefault = 10 * time.Minute
	restLong    = 60 * time.Minute
)

// Variables for the tests only.
var (
	workerPrepareTime = 20 * time.Second // one light worker's part of a start
	workerChooseTime  = 40 * time.Second // a new light worker is tried only this early in a start
)

// lostTurnTime is how long after its start a turn nobody waits for may still occupy its worker:
// GAOS stops waiting after 660 s, the worker lets a job run for 30 minutes. A variable for the tests.
var lostTurnTime = 35 * time.Minute

var workerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`) // TaskRun.provider's pattern

type lightWorker struct {
	Name   string
	Places int
	pos    int // its entry in the setting, which is how the log names it
}

// lightWorkers reads GAOS_LIGHT_WORKERS, a comma list of provider=places, on every call, and how
// many light turns the profile may run (profile=N). A wrong entry is ignored and logged by its
// position, never by its text.
func lightWorkers() (workers []lightWorker, profile int) {
	profile = profilePlaces
	for i, entry := range strings.Split(os.Getenv("GAOS_LIGHT_WORKERS"), ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		name, value, ok := strings.Cut(entry, "=")
		name = strings.TrimSpace(name)
		n, err := strconv.Atoi(strings.TrimSpace(value))
		least := 1
		if name == "profile" {
			least = 0
		}
		if !ok || err != nil || n < least || n > maxParallelTurns || !workerName.MatchString(name) {
			logOnce(fmt.Sprintf("light workers: entry %d of GAOS_LIGHT_WORKERS is not provider=places with 1 to %d places; it is ignored", i+1, maxParallelTurns))
			continue
		}
		if name == "profile" {
			profile = n
			continue
		}
		if at := slices.IndexFunc(workers, func(w lightWorker) bool { return w.Name == name }); at >= 0 {
			workers[at].Places = n
			continue
		}
		if len(workers) == maxLightWorkers {
			logOnce(fmt.Sprintf("light workers: entry %d of GAOS_LIGHT_WORKERS is ignored; at most %d workers are used", i+1, maxLightWorkers))
			continue
		}
		workers = append(workers, lightWorker{Name: name, Places: n, pos: i + 1})
	}
	return workers, profile
}

// lightWorkersNamed reports whether the setting names a valid worker, whatever a product's limit is.
func lightWorkersNamed() bool {
	w, _ := lightWorkers()
	return len(w) > 0
}

// lightWorkersLine is what boot says about the setting, "" when there is nothing to say.
func lightWorkersLine() string {
	workers, profile := lightWorkers()
	if len(workers) == 0 {
		return ""
	}
	places := 0
	for _, w := range workers {
		places += w.Places
	}
	return fmt.Sprintf("light workers: %d workers, %d places, profile %d", len(workers), places, profile)
}

func hasProvider(list []string, name string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(strings.TrimSpace(v), name) })
}

// lightPoolLocked is the pool a product's light cards may use. No worker means it is off: the
// setting is empty, the product runs one turn at a time, or its packets must stay on their host.
// Caller holds s.mu.
func (s *MemStore) lightPoolLocked(productID string) (workers []lightWorker, profile int) {
	all, profile := lightWorkers()
	if len(all) == 0 || parallelLimit(productID) == 1 {
		return nil, profile
	}
	if s.egressTargetLocked().Local {
		logOnce("light workers: not used while the default AI profile is local; its packets stay on their own host")
		return nil, profile
	}
	own := s.workspaceVendorsLocked(s.masterPtr(productID))
	for _, w := range all {
		if hasProvider(own, w.Name) {
			logOnce(fmt.Sprintf("light workers: entry %d of GAOS_LIGHT_WORKERS is a provider the product already uses; it is ignored", w.pos))
			continue
		}
		workers = append(workers, w)
	}
	return workers, profile
}

// lightWorkerListedLocked reports whether a product may use the worker now. Caller holds s.mu.
func (s *MemStore) lightWorkerListedLocked(productID, worker string) bool {
	workers, _ := s.lightPoolLocked(productID)
	return slices.ContainsFunc(workers, func(w lightWorker) bool { return w.Name == worker })
}

// onLightWorkerLocked reports whether a run went to a light worker. It reads only the record, so
// it also holds after a restart and for a worker that left the setting. Caller holds s.mu.
func (s *MemStore) onLightWorkerLocked(r *TaskRunRecord) bool {
	return r != nil && isRunWorkspace(r.Workspace) &&
		!hasProvider(s.workspaceVendorsLocked(s.masterPtr(r.DeskID)), runVendor(*r))
}

// lightUseLocked counts the places in use, of every product: by light worker, and on the profile.
// Caller holds s.mu.
func (s *MemStore) lightUseLocked() (byWorker map[string]int, profile int) {
	byWorker = map[string]int{}
	for i := range s.tasks {
		t := &s.tasks[i]
		if st, ok := s.starting[t.ID]; ok {
			switch {
			case st.worker != "":
				byWorker[st.worker]++
			case !st.main && taskKind(t.Kind) != TaskKindReview:
				profile++
			}
			continue
		}
		if t.Status != StatusDispatched && t.Status != StatusRunning {
			continue
		}
		switch last := s.lastRunLocked(t.ID); {
		case last == nil || !isRunWorkspace(last.Workspace):
		case s.onLightWorkerLocked(last):
			byWorker[last.Provider]++
		default:
			profile++
		}
	}
	return byWorker, profile
}

// restingLocked reports whether a worker ("" is the profile) is given no light card now. A worker
// also rests while a turn that was lost on it may still run there, which the runs say: that part
// survives a restart. Caller holds s.mu.
func (s *MemStore) restingLocked(worker string) bool {
	now := autoFixNow()
	if now < s.rests[worker] {
		return true
	}
	if worker == "" {
		return false
	}
	for i := range s.runs {
		r := &s.runs[i]
		if r.Provider == worker && (r.FailureSignature == SigGatewayFailed || r.FailureSignature == SigRequestLost) &&
			now < r.StartedAt+int64(lostTurnTime/time.Second) {
			return true
		}
	}
	return false
}

// lightChoice is where a light card starts: a light worker, or the profile when worker is empty.
// resume: it goes on in the session its last attempt asked its question in.
type lightChoice struct {
	worker string
	resume bool
}

// chooseWorkerLocked picks the place of one light card: the one that holds its session after an
// answer, else the light worker with the most free places, else the profile. workersToo is false
// when a start has no time left for another worker. Caller holds s.mu, and records the choice in
// the card's start under the same lock.
func (s *MemStore) chooseWorkerLocked(t *TaskRecord, workersToo bool) (lightChoice, bool) {
	workers, profile := s.lightPoolLocked(t.DeskID)
	use, onProfile := s.lightUseLocked()
	if st, ok := s.starting[t.ID]; ok { // choosing again: its own place is not taken
		if st.worker != "" {
			use[st.worker]--
		} else {
			onProfile--
		}
	}
	free := func(w lightWorker) int {
		if !workersToo || s.restingLocked(w.Name) {
			return 0
		}
		return w.Places - use[w.Name]
	}
	profileFree := onProfile < profile && !s.restingLocked("")

	if last := s.lastRunLocked(t.ID); last != nil && isRunWorkspace(last.Workspace) && last.SessionID != "" &&
		s.answerResumesLocked(t.ID, last, time.Now().Unix()) {
		if !s.onLightWorkerLocked(last) {
			if profileFree {
				return lightChoice{resume: true}, true
			}
		} else if i := slices.IndexFunc(workers, func(w lightWorker) bool { return w.Name == last.Provider }); i >= 0 && free(workers[i]) > 0 {
			return lightChoice{worker: last.Provider, resume: true}, true
		}
	}
	best, most := "", 0
	for _, w := range workers {
		if n := free(w); n > most {
			best, most = w.Name, n
		}
	}
	if best != "" {
		return lightChoice{worker: best}, true
	}
	return lightChoice{}, profileFree
}

// startWait is a start that ends without a turn for a reason that is not the card's: the card
// stays READY and the desk is untouched. pause: the unattended pass leaves the product's light
// cards alone for a while, because nothing rests that would make the next ask cheap.
type startWait struct {
	reason string
	pause  bool
}

func (e *startWait) Error() string        { return e.reason }
func (e *startWait) Is(target error) bool { return target == ErrRejected }

func noWorkerFree(taskID string) error {
	return &startWait{reason: taskID + " waits: every worker for planners and reviews is busy or resting (BR-38)"}
}

// saysNothingAboutTheWorker: the switch, GAOS's own configuration, or a gateway that was never
// reached. No worker rests for these.
func saysNothingAboutTheWorker(err error) bool {
	return errors.Is(err, errAIMOff) || errors.Is(err, errNoGatewayClient) || errors.Is(err, ErrNoAdminKey) ||
		errors.Is(err, errGatewayNotReached) || errors.Is(err, errProxyAnswered)
}

// restWorker makes a worker ("" is the profile) rest for as long as the error says (design §4).
// Caller holds no lock.
func (s *MemStore) restWorker(deskID, worker string, err error) {
	long := errors.Is(err, errForeignWorkspace) || errors.Is(err, errDigestMismatch)
	switch {
	case saysNothingAboutTheWorker(err):
		return
	case worker == "":
		s.restFor(worker, restDefault, err.Error())
	case long, errors.Is(err, ErrQuotaExhausted):
		s.restFor(worker, restLong, err.Error())
	default:
		s.restFor(worker, restDefault, err.Error())
	}
	if long && worker != "" {
		s.emitLocked(WorkspaceProvisioned, deskID,
			fmt.Sprintf("the light worker %s gets no card for %d minutes: %s", worker, int(restLong/time.Minute), capRunes(err.Error(), 300)),
			KindWarn, EventPayload{Reason: capRunes(err.Error(), 300)})
	}
}

func (s *MemStore) restFor(worker string, d time.Duration, why string) {
	s.restUntil(worker, autoFixNow()+int64(d/time.Second), why)
}

// restUntil never shortens a rest.
func (s *MemStore) restUntil(worker string, until int64, why string) {
	s.mu.Lock()
	if s.rests == nil {
		s.rests = map[string]int64{}
	}
	longer := until > s.rests[worker]
	if longer {
		s.rests[worker] = until
	}
	s.mu.Unlock()
	if longer {
		name := worker
		if name == "" {
			name = "the profile"
		}
		log.Printf("light workers: %s rests until %s: %s", name, time.Unix(until, 0).Format(time.TimeOnly), capRunes(why, 300))
	}
}

// clearLight is clearFor for a light card with the pool on: when a place does not prepare the
// workspace it rests, and the next one is chosen, until one does or none is left. Every worker
// has 20 seconds and new ones are tried only early in the start, so the profile always has its
// own time. The caller may go away meanwhile; that is no fault of a worker.
func (s *MemStore) clearLight(ctx context.Context, d Dispatch, attempt int, ch lightChoice) (Cleared, EgressVerdict, error) {
	ctx = context.WithoutCancel(ctx)
	began := time.Now()
	for {
		cctx, cancel := ctx, context.CancelFunc(func() {})
		if ch.worker != "" {
			cctx, cancel = context.WithTimeout(ctx, workerPrepareTime)
		}
		c, v, err := s.clearFor(cctx, d, attempt)
		cancel()
		var wait *prepareWait
		if !errors.As(err, &wait) {
			return c, v, err
		}
		if saysNothingAboutTheWorker(err) {
			return Cleared{}, v, &startWait{reason: wait.reason, pause: true}
		}
		s.restWorker(d.DeskID, ch.worker, err)
		s.mu.Lock()
		t := s.taskPtr(d.TaskID)
		st, claimed := s.starting[d.TaskID]
		ok := t != nil && claimed
		if ok {
			ch, ok = s.chooseWorkerLocked(t, time.Since(began) < workerChooseTime)
		}
		if !ok {
			s.mu.Unlock()
			return Cleared{}, v, noWorkerFree(d.TaskID)
		}
		st.worker, st.resume = ch.worker, ch.resume
		s.starting[d.TaskID] = st
		s.mu.Unlock()
	}
}

// toWorkerLocked addresses a packet to the light worker its start chose, in place of the profile
// (§3.3). It returns the run workspace and whether the card resumes in it. Caller holds s.mu.
func (s *MemStore) toWorkerLocked(pkt *Packet, t *TaskRecord, st start, gone bool) (runWS string, resumed bool) {
	pkt.Worker, pkt.Vendor, pkt.Model = st.worker, st.worker, ""
	last := s.lastRunLocked(t.ID)
	if st.resume && !gone && last != nil {
		pkt.SessionID, pkt.SessionReason = last.SessionID, ""
		pkt.WorkspaceID = last.Workspace
		return pkt.WorkspaceID, true
	}
	pkt.SessionID, pkt.SessionReason = "", SessionWorkspace
	switch {
	case gone:
		pkt.SessionReason = SessionLostReason
	case last == nil:
		pkt.SessionReason = SessionFirst
	}
	pkt.WorkspaceID = s.adapter.(WorkspaceGateway).RunWorkspaceFor(t.DeskID, pkt.RunID)
	return pkt.WorkspaceID, false
}

// lightTurn is one turn on a light worker: a submit to that provider, with its own default model
// and no fallback, then the poll. When the gateway was never reached nothing was sent, and the
// card can start again anywhere. Otherwise the turn may be running: whatever is asked then is
// asked under the same request id, which starts no second turn.
func (a *AIMAdapter) lightTurn(ctx context.Context, cl *AIMClient, c Cleared, sessionID, prompt, wsID string) (Attempt, error) {
	p := c.Packet()
	reqID := a.RequestIDFor(p.RunID)
	req := ChatRequest{Prompt: prompt, Provider: p.Worker, AskUser: true, Caller: "gaos", NoFallback: true}
	if sessionID != "" {
		req.SessionID = sessionID
	} else {
		req.NewSession, req.WorkspaceID = true, wsID
	}
	sent := false // a request of this id may have been accepted
	send := func(post func(context.Context) error) error {
		err := post(ctx)
		if errors.Is(err, ErrGatewayTransient) && !errors.Is(err, errGatewayNotReached) {
			sent = true
		}
		if sent && errors.Is(err, ErrGatewayUnreachable) {
			err = a.untilAnswered(ctx, post)
		}
		return err
	}
	submit := func(ctx context.Context) error { return cl.Submit(ctx, reqID, req) }
	var err error
	if ans := p.Answer; ans != nil && ans.QuestionID != "" && sessionID != "" {
		err = send(func(ctx context.Context) error {
			return cl.SubmitAnswer(ctx, ans.QuestionID, reqID, AnswerRequest{Choice: ans.Choice, Text: ans.Text, Prompt: prompt})
		})
		if err != nil && !errors.Is(err, ErrGatewayUnreachable) {
			err = send(submit)
		}
	} else {
		err = send(submit)
	}
	if err != nil && !sent {
		if errors.Is(err, ErrSessionGone) {
			att, _ := a.answered(c, err)
			att.Prompt, att.RequestID = prompt, reqID
			return att, nil
		}
		return Attempt{}, err
	}
	att, err, _ := a.pollWith(ctx, cl, c, reqID)
	att.Prompt = prompt
	return att, err
}

// decorateCardsWorkerLocked names the light worker on a light card whose latest attempt went to
// one, in place of the profile's first provider. Caller holds s.mu.
func (s *MemStore) decorateCardsWorkerLocked(cards []BoardCard) {
	at := map[string]int{}
	for i, c := range cards {
		if isLightRole(c.Role) {
			at[c.ID] = i
		}
	}
	last := map[string]*TaskRunRecord{}
	for i := range s.runs {
		r := &s.runs[i]
		if _, ok := at[r.TaskID]; ok && (last[r.TaskID] == nil || r.Attempt > last[r.TaskID].Attempt) {
			last[r.TaskID] = r
		}
	}
	for id, r := range last {
		if s.onLightWorkerLocked(r) {
			cards[at[id]].Vendor = r.Provider
		}
	}
}
