package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// The ai-manager switch (D-133, BR-77, docs/designs/aimanager-switch.md).
//
// One on/off value for the deployment, ON unless an auto-fix admin turned it off (D-134 reversed the
// D-133 default; GAOS_AI_DEFAULT=off starts a store with no saved row off). While it is off no
// turn starts, GAOS starts no request to ai-manager, and a message from outside that would give an
// agent work is dropped with one bell notice. Every gate reads the atomic mirror, never the store's
// lock: ArcadeStore holds its mutex across workspace calls.

// AISwitch is the switch as it is recorded.
type AISwitch struct {
	On        bool
	Rev       int    // 0 if never changed; +1 per change
	ChangedBy string // actorHandle of the account, never its email
	ChangedAt int64  // epoch seconds
	// BootOff: off only because this boot's provider check failed (D-142). Never saved.
	BootOff bool
}

// aiDefaultOn is what a store with no saved row starts from (D-134): on, unless GAOS_AI_DEFAULT is
// off, 0 or false. A saved row always wins over it.
var aiDefaultOn = aiDefaultFromEnv()

func aiDefaultFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GAOS_AI_DEFAULT"))) {
	case "off", "0", "false":
		return false
	}
	return true
}

// downgradeUnsetSwitch is the boot rule for a failed provider check (D-134). A switch nobody ever
// changed (Rev 0, no saved row) is on only because that is the default, so a gateway that cannot
// be reached turns it off in memory, writes no row and lets the board boot. A switch an admin
// turned on keeps the old rule: the boot fails. It reports whether it downgraded.
// recoverBootSwitch undoes it once the gateway answers (D-142).
func downgradeUnsetSwitch(st Store) bool {
	return st.bootSwitchOff()
}

// bootSwitchRetry is how often a switch that is off for the boot asks the gateway again.
const bootSwitchRetry = time.Minute

// recoverBootSwitch is one retry of the failed boot check. It turns on only a switch that
// downgradeUnsetSwitch turned off, never one an admin or GAOS_AI_DEFAULT turned off, and writes no
// row. done says there is nothing left to retry; on says this call turned the switch on.
func recoverBootSwitch(ctx context.Context, st Store, ad Adapter) (done, on bool) {
	sw, err := st.AISwitch(ctx)
	if err != nil {
		return false, false
	}
	if !sw.BootOff {
		return true, false
	}
	if probeAdapter(ctx, ad) != nil {
		return false, false
	}
	// An admin may have changed the switch during the probe; bootSwitchOn checks again under the lock.
	return true, st.bootSwitchOn()
}

// retryBootSwitch runs recoverBootSwitch until the gateway answers or an admin decides.
func (s *server) retryBootSwitch(ctx context.Context) {
	t := time.NewTicker(bootSwitchRetry)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			done, on := recoverBootSwitch(ctx, s.store, s.adapter)
			if on {
				s.probedAt.Store(time.Now().Unix())
				log.Printf("ai switch: the gateway answered the provider check; the default-on switch is on again")
			}
			if done {
				return
			}
		}
	}
}

const (
	// noticeAIDropped and noticeAISwitch are the switch's two notice kinds. Neither is ever sent.
	noticeAIDropped = "ai:dropped"
	noticeAISwitch  = "ai:switch"
	// aiNoticeSubject stands where a product id would: the switch belongs to the deployment.
	aiNoticeSubject = "ai-manager"
	// skipAIOff is Result.Skipped (and the API's and the QA tool's reason) for a drop.
	skipAIOff = "ai-off"
	// aiOffRefusal is what an operator reads when the switch refuses an action.
	aiOffRefusal = "AI manager is disabled (Integrations)"
)

// The closed set of what a drop notice says was captured.
const (
	aiPROpened   = "Pull request opened"
	aiPRMerged   = "Pull request merged"
	aiReview     = "Review submitted on"
	aiAPIRequest = "API task request"
	aiDefect     = "Defect report"
	aiUnitFail   = "Unit test failure on"
)

var errAIStale = reject("The switch changed since this page was loaded; reload and try again.")

// switchedOnFlag is a flag of its own that reads on, for the check that runs before the switch is.
func switchedOnFlag() *atomic.Bool {
	f := &atomic.Bool{}
	f.Store(true)
	return f
}

func (s *MemStore) aiEnabled() bool { return s.aiOn.Load() }

// AIFlag is the live value, for the gateway client.
func (s *MemStore) AIFlag() *atomic.Bool { return &s.aiOn }

func (s *MemStore) AISwitch(ctx context.Context) (AISwitch, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.ai
	a.On, a.BootOff = s.aiOn.Load(), s.aiBootOff
	return a, nil
}

// bootSwitchOff turns a never-changed switch off for this boot only.
func (s *MemStore) bootSwitchOff() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ai.Rev != 0 {
		return false
	}
	s.aiBootOff = true
	s.aiOn.Store(false)
	return true
}

// bootSwitchOn undoes bootSwitchOff, unless the switch was changed since.
func (s *MemStore) bootSwitchOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.aiBootOff {
		return false
	}
	s.aiBootOff = false
	s.aiOn.Store(true)
	return true
}

// restoreAISwitch puts a loaded row back.
func (s *MemStore) restoreAISwitch(a AISwitch) {
	s.ai, s.aiBootOff = a, false
	s.aiOn.Store(a.On)
}

// SetAISwitch records a change. Switching on needs the revision the page showed, so a slow "on"
// cannot overwrite a later "off"; switching off always applies.
func (s *MemStore) SetAISwitch(ctx context.Context, on bool, rev int, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on && rev != s.ai.Rev {
		return Result{}, errAIStale
	}
	next := AISwitch{On: on, Rev: s.ai.Rev + 1, ChangedBy: actorHandle(actor), ChangedAt: time.Now().Unix()}
	s.restoreAISwitch(next)
	word := "off"
	if on {
		word = "on"
	}
	ev := s.raiseLocked(aiNoticeSubject, NoticeIn{Kind: noticeAISwitch,
		Text: "AI manager switched " + word + " by " + next.ChangedBy})
	return Result{Floor: s.floor(), NewEvents: []Event{ev}, AISwitch: &next,
		Toast: "AI manager is " + word + "."}, nil
}

// aiDropText is a drop notice's line. aiDropIsReview reads it back through this same function.
func aiDropText(what, ref, agent string) string {
	return what + " " + ref + ": action for the " + agent + " agent dropped, AI manager is currently disabled."
}

// aiDropIsReview reports whether a notice says the review of an opened pull request was dropped (D-143).
func aiDropIsReview(n Notice) bool {
	if n.Kind != noticeAIDropped {
		return false
	}
	for _, role := range reviewerRoles {
		if n.Text == aiDropText(aiPROpened, n.Ref, role) {
			return true
		}
	}
	return false
}

// aiDropLocked records that a message was captured and its work dropped: one bell notice in the
// caller's mutation, never through the notifier. ref is "owner/repo#n" or a defect's reference;
// no title or body from outside goes into the line. A repeat of the same line since the switch
// last changed, and anything past the bell's daily cap, emits nothing. Caller holds s.mu.
func (s *MemStore) aiDropLocked(productID, what, ref, agent string) []Event {
	text := aiDropText(what, ref, agent)
	today := time.Now().Unix() / 86400
	n := 0
	idx := s.noticeIdxLocked()
	for k := len(idx) - 1; k >= 0; k-- {
		e := s.events[idx[k]]
		if e.At < s.ai.ChangedAt && e.At/86400 < today {
			break
		}
		if e.DeskID != productID || e.Payload.Rule != noticeAIDropped {
			continue
		}
		if e.Text == text && e.At >= s.ai.ChangedAt {
			return nil
		}
		if e.At/86400 == today {
			n++
		}
	}
	if n >= noticeDailyCap {
		return nil
	}
	return []Event{s.raiseLocked(productID, NoticeIn{Kind: noticeAIDropped, Text: text, Ref: ref})}
}

func aiPRRef(repo string, number int) string { return repo + "#" + strconv.Itoa(number) }

func (s *ArcadeStore) AIFlag() *atomic.Bool { return s.proj.AIFlag() }

func (s *ArcadeStore) AISwitch(ctx context.Context) (AISwitch, error) { return s.proj.AISwitch(ctx) }

func (s *ArcadeStore) bootSwitchOff() bool { return s.proj.bootSwitchOff() }

func (s *ArcadeStore) bootSwitchOn() bool { return s.proj.bootSwitchOn() }

func (s *ArcadeStore) SetAISwitch(ctx context.Context, on bool, rev int, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.SetAISwitch(ctx, on, rev, actor) })
}

func (s *ArcadeStore) writeAISwitch(ctx context.Context, tx *ArcadeTx, a AISwitch) error {
	return s.upsert(ctx, tx, "AiSwitch", s.tenant+"-ai-manager", map[string]any{
		"enabled": a.On, "rev": a.Rev, "changedBy": a.ChangedBy, "changedAt": a.ChangedAt,
	})
}

// loadAISwitch answers false when no row was ever written.
func (s *ArcadeStore) loadAISwitch(ctx context.Context) (AISwitch, bool, error) {
	var rows []struct {
		Enabled   bool   `json:"enabled"`
		Rev       int    `json:"rev"`
		ChangedBy string `json:"changedBy"`
		ChangedAt int64  `json:"changedAt"`
	}
	if err := s.arc.Query(ctx,
		`SELECT enabled, rev, changedBy, changedAt FROM AiSwitch WHERE tenantId = :t`,
		map[string]any{"t": s.tenant}, &rows); err != nil {
		return AISwitch{}, false, err
	}
	if len(rows) == 0 {
		return AISwitch{}, false, nil
	}
	r := rows[0]
	return AISwitch{On: r.Enabled, Rev: r.Rev, ChangedBy: r.ChangedBy, ChangedAt: r.ChangedAt}, true, nil
}

func (readOnly) SetAISwitch(context.Context, bool, int, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
