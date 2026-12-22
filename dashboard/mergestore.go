package main

// The merge write-back's store side (D-132, docs/designs/merged-pr-task-status.md §5.2-§5.3): a
// compare-and-set patch of one review row's merge state, the confirmation lookup by token hash, and
// the one use of a confirmation. Everything lives on PullRequest rows (schema/26).

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// The MergeNote vocabulary (§4.3). Only a wait's carrier holds anything but MergeGrouped.
const (
	MergePending     = "pending"
	MergeCodeChanged = "codechanged"
	MergeGrouped     = "grouped"
	MergeOff         = "off"
	MergeUnknown     = "unknown"
	MergeSkipped     = "skipped"
	MergeRecorded    = "recorded"
	MergeAlready     = "already"
	MergeMinting     = "minting"
	MergeConfirm     = "confirm"
	MergeExpired     = "expired"
	MergeRefused     = "refused"
	MergeUnchecked   = "unchecked"
)

// mergeNotes is the closed vocabulary; SetMergeState refuses anything else.
var mergeNotes = map[string]bool{MergePending: true, MergeCodeChanged: true, MergeGrouped: true, MergeOff: true,
	MergeUnknown: true, MergeSkipped: true, MergeRecorded: true, MergeAlready: true, MergeMinting: true,
	MergeConfirm: true, MergeExpired: true, MergeRefused: true, MergeUnchecked: true}

var (
	errMergeConflict = errors.New("merge: the row changed since it was read")
	errMergeNote     = errors.New("merge: not a merge state")
)

// MergePatch is one change to a row's merge state (§5.3). IfNote is required: the MergeNote the
// caller read. The clear flags apply first, then the fields that are set.
type MergePatch struct {
	IfNote                      string
	Note, Code                  string
	Hash, Person, Task, Outcome string
	Expires, UsedAt             int64
	ClearPerson                 bool // ConfirmPerson only
	ClearUsed                   bool // ConfirmUsedAt (ConfirmOutcome is set by the caller)
	ClearConfirm                bool // all six: Hash, Person, Expires, UsedAt, Outcome, Task
	DropNonce                   bool // ConfirmTask without its "nonce" key
}

// ConfirmState is what a confirmation link answers now (§5.5).
type ConfirmState int

const (
	ConfirmUnknown ConfirmState = iota
	ConfirmExpired
	ConfirmBusy
	ConfirmCooling
	ConfirmUsed
	ConfirmValid
)

// Confirmation timings (§5.5-§5.6).
const (
	confirmTTL       = 24 * time.Hour
	confirmBusyFor   = 30 * time.Second
	confirmCoolFor   = 60 * time.Second
	confirmReleased  = "released:"
	confirmAccepting = "accepting"
	confirmRejected  = "rejected"
)

// confirmTask is ConfirmTask's JSON (§5.1 step 8).
type confirmTask struct {
	Code    string `json:"code"`
	Product string `json:"product"`
	Conn    string `json:"conn"`
	Nonce   string `json:"nonce,omitempty"`
	Title   string `json:"title,omitempty"`
	URL     string `json:"url,omitempty"`
}

func (t confirmTask) json() string {
	b, _ := json.Marshal(t)
	return string(b)
}

func confirmTaskOf(s string) confirmTask {
	var t confirmTask
	_ = json.Unmarshal([]byte(s), &t)
	return t
}

// confirmStateOf is §5.5's one order of checks, read-only, for a row that holds hash.
func confirmStateOf(p PullRequest, now time.Time) ConfirmState {
	switch {
	case p.MergeNote == MergeMinting:
		return ConfirmBusy
	case p.MergeNote != MergeConfirm:
		return ConfirmUsed
	}
	if at, ok := strings.CutPrefix(p.ConfirmOutcome, confirmReleased); ok {
		if n, err := strconv.ParseInt(at, 10, 64); err == nil && now.Sub(time.Unix(n, 0)) < confirmCoolFor {
			return ConfirmCooling
		}
	}
	if p.ConfirmOutcome == confirmAccepting && p.ConfirmUsedAt > 0 && now.Sub(time.Unix(p.ConfirmUsedAt, 0)) < confirmBusyFor {
		return ConfirmBusy
	}
	if now.Unix() >= p.ConfirmExpires {
		return ConfirmExpired
	}
	if p.ConfirmUsedAt != 0 && p.ConfirmOutcome != confirmAccepting {
		return ConfirmUsed
	}
	return ConfirmValid
}

// applyMergePatchLocked is the patch on a row; the caller holds s.mu and has checked IfNote.
func (s *MemStore) applyMergePatchLocked(cur *PullRequest, p MergePatch) {
	if p.ClearConfirm {
		if cur.ConfirmHash != "" {
			delete(s.confirmByHash, cur.ConfirmHash)
		}
		cur.ConfirmHash, cur.ConfirmPerson, cur.ConfirmExpires, cur.ConfirmUsedAt, cur.ConfirmOutcome, cur.ConfirmTask = "", "", 0, 0, "", ""
	}
	if p.ClearPerson {
		cur.ConfirmPerson = ""
	}
	if p.ClearUsed {
		cur.ConfirmUsedAt = 0
	}
	if p.DropNonce && cur.ConfirmTask != "" {
		t := confirmTaskOf(cur.ConfirmTask)
		t.Nonce = ""
		cur.ConfirmTask = t.json()
	}
	if p.Note != "" {
		cur.MergeNote = p.Note
	}
	if p.Code != "" {
		cur.MergeCode = p.Code
	}
	if p.Hash != "" {
		if cur.ConfirmHash != "" && cur.ConfirmHash != p.Hash {
			delete(s.confirmByHash, cur.ConfirmHash)
		}
		cur.ConfirmHash = p.Hash
		s.confirmByHash[p.Hash] = cur.Key
	}
	if p.Person != "" {
		cur.ConfirmPerson = p.Person
	}
	if p.Task != "" {
		cur.ConfirmTask = p.Task
	}
	if p.Outcome != "" {
		cur.ConfirmOutcome = p.Outcome
	}
	if p.Expires != 0 {
		cur.ConfirmExpires = p.Expires
	}
	if p.UsedAt != 0 {
		cur.ConfirmUsedAt = p.UsedAt
	}
}

// SetMergeState is §5.3's compare-and-set: errMergeConflict when the row's MergeNote is no longer
// IfNote.
func (s *MemStore) SetMergeState(ctx context.Context, productID, key string, p MergePatch) (Result, error) {
	if p.Note != "" && !mergeNotes[p.Note] {
		return Result{}, errMergeNote
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.pullRequests[key]
	if !ok || cur.ProductID != productID {
		return Result{}, ErrNotFound
	}
	if cur.MergeNote != p.IfNote {
		return Result{}, errMergeConflict
	}
	s.applyMergePatchLocked(&cur, p)
	s.pullRequests[key] = cur
	return Result{PullRequests: []PullRequest{cur}}, nil
}

func (s *ArcadeStore) SetMergeState(ctx context.Context, productID, key string, p MergePatch) (Result, error) {
	run := s.mutate
	if p.Note == MergeMinting {
		run = s.mutateDurable // the confirmation link is sent on success
	}
	return run(ctx, func() (Result, error) { return s.proj.SetMergeState(ctx, productID, key, p) })
}

func (readOnly) SetMergeState(context.Context, string, string, MergePatch) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// MergeConfirmByHash is the row that holds a confirmation's token hash.
func (s *MemStore) MergeConfirmByHash(ctx context.Context, hash string) (PullRequest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.confirmRowLocked(hash)
}

func (s *MemStore) confirmRowLocked(hash string) (PullRequest, error) {
	key, ok := s.confirmByHash[hash]
	if !ok || hash == "" {
		return PullRequest{}, ErrNotFound
	}
	p, ok := s.pullRequests[key]
	if !ok || p.ConfirmHash != hash {
		return PullRequest{}, ErrNotFound
	}
	return p, nil
}

func (s *ArcadeStore) MergeConfirmByHash(ctx context.Context, hash string) (PullRequest, error) {
	return s.proj.MergeConfirmByHash(ctx, hash)
}

func (readOnly) MergeConfirmByHash(context.Context, string) (PullRequest, error) {
	return PullRequest{}, reject(replayRefusal)
}

// UseMergeConfirm is §5.6's compare-and-set: on ConfirmValid only, it marks the token used. A reject
// finishes in the same write (refused, no person, no nonce); an accept is left "accepting".
func (s *MemStore) UseMergeConfirm(ctx context.Context, hash, action string, now time.Time) (PullRequest, ConfirmState, Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.confirmRowLocked(hash)
	if err != nil {
		return PullRequest{}, ConfirmUnknown, Result{}, err
	}
	st := confirmStateOf(cur, now)
	if st != ConfirmValid {
		return cur, st, Result{}, nil
	}
	cur.ConfirmUsedAt = now.Unix()
	if action == "reject" {
		s.applyMergePatchLocked(&cur, MergePatch{Note: MergeRefused, Outcome: confirmRejected, ClearPerson: true, DropNonce: true})
	} else {
		cur.ConfirmOutcome = confirmAccepting
	}
	s.pullRequests[cur.Key] = cur
	return cur, ConfirmValid, Result{PullRequests: []PullRequest{cur}}, nil
}

func (s *ArcadeStore) UseMergeConfirm(ctx context.Context, hash, action string, now time.Time) (PullRequest, ConfirmState, Result, error) {
	var (
		row PullRequest
		st  ConfirmState
	)
	res, err := s.mutateDurable(ctx, func() (Result, error) {
		var res Result
		var err error
		row, st, res, err = s.proj.UseMergeConfirm(ctx, hash, action, now)
		return res, err
	})
	return row, st, res, err
}

func (readOnly) UseMergeConfirm(context.Context, string, string, time.Time) (PullRequest, ConfirmState, Result, error) {
	return PullRequest{}, ConfirmUnknown, Result{}, reject(replayRefusal)
}
