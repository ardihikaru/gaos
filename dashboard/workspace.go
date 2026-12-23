package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
)

// The product's workspace. M14.4, D-058..D-060, BR-38, BR-39, BR-42.
//
// One product has one ai-manager workspace, named by id and never by path
// (BR-42): gaos-<tenant>-<product>, derived once and never renamed, because
// ai-claude-cli keys stored transcripts by it. GAOS provisions it through the
// upstream API (D-059), writes the product's published Blueprint into it, and
// remembers which version and digest the workspace now holds. A dispatch whose
// product has a published Blueprint the workspace does not hold is refused as
// drift (BR-39) — the model would otherwise run under rules the record says
// it never saw.

// WorkspaceCopy is GAOS's record of ONE workspace: its id, and what each
// vendor's copy of it holds.
type WorkspaceCopy struct {
	ID            string // gaos-<tenant>-<product>
	ProvisionedAt int64
	SyncedVersion int    // the BlueprintVersion.N the workspace holds; 0 = none
	SyncedDigest  string // that version's digest, as the worker reported it
	SyncedAt      int64

	// Others is what the copy on each vendor other than Claude holds (M16):
	// one workspace id, provisioned on every vendor the product's policy
	// uses. Claude's copy stays in the three fields above, where every record
	// written before M16 has it.
	Others map[string]WorkspaceSync
}

// ProductWorkspace is the product's workspaces: the one its own turns run in,
// and the one its reviews run in (M17.5, D-071). The reviewer holds the same
// standing files — the published Blueprint, whole — in its own root, so a
// reviewer cannot reach the author's files.
type ProductWorkspace struct {
	WorkspaceCopy
	Review WorkspaceCopy
}

// WorkspaceSync is what one vendor's copy of the workspace holds.
type WorkspaceSync struct {
	Version int
	Digest  string
	At      int64
}

// Holds reports what vendor's copy of the workspace holds.
func (w WorkspaceCopy) Holds(vendor string) WorkspaceSync {
	if vendor == VendorClaude || vendor == "" {
		return WorkspaceSync{Version: w.SyncedVersion, Digest: w.SyncedDigest, At: w.SyncedAt}
	}
	return w.Others[vendor]
}

// setHolds records what vendor's copy now holds.
func (w *WorkspaceCopy) setHolds(vendor string, h WorkspaceSync) {
	if vendor == VendorClaude || vendor == "" {
		w.SyncedVersion, w.SyncedDigest, w.SyncedAt = h.Version, h.Digest, h.At
		return
	}
	if w.Others == nil {
		w.Others = map[string]WorkspaceSync{}
	}
	w.Others[vendor] = h
}

// Clone deep-copies the per-vendor map.
func (w WorkspaceCopy) Clone() WorkspaceCopy {
	c := w
	if w.Others != nil {
		c.Others = make(map[string]WorkspaceSync, len(w.Others))
		for k, v := range w.Others {
			c.Others[k] = v
		}
	}
	return c
}

// Clone deep-copies both workspaces' per-vendor maps.
func (w ProductWorkspace) Clone() ProductWorkspace {
	c := w
	c.WorkspaceCopy = w.WorkspaceCopy.Clone()
	c.Review = w.Review.Clone()
	return c
}

// WorkspaceGateway is what an adapter offers when model work runs in a
// remote, provisioned workspace. It is a capability, asserted by type, and
// never a branch on the invocation mode (BR-33): an adapter that has no
// workspace to keep in step simply does not implement it.
type WorkspaceGateway interface {
	WorkspaceFor(productID string) string
	// ReviewWorkspaceFor is the reviewer's own workspace for a product
	// (M17.5, D-071): a second root holding the same standing files, so a
	// review never runs in the author's folder.
	ReviewWorkspaceFor(productID string) string
	// RunWorkspaceFor is the workspace of one attempt at a card that needs no
	// product folder (D-146). No other card ever runs in it.
	RunWorkspaceFor(productID, runID string) string
	// SyncWorkspace makes vendor's copy of the workspace hold exactly files,
	// provisioning it first if needed, and returns the digest it now reports.
	SyncWorkspace(ctx context.Context, vendor, workspaceID string, files []BlueprintFile) (digest string, provisioned bool, err error)
	// WorkspaceDigest is the digest vendor's copy reports now, read after a
	// turn to catch a model that rewrote its own instructions.
	WorkspaceDigest(ctx context.Context, vendor, workspaceID string) (string, error)
}

// Drift and refusal rules, beside egress's own (D-052 made DispatchRefused
// the one event for every refused dispatch).
const (
	RuleBlueprintDrift  = "blueprint-drift"
	RuleEgressBlueprint = "egress-blueprint"
	// RuleObservedDrift is drift seen AFTER a turn (T-156): the workspace no
	// longer holds the version the attempt pinned, or the context the worker
	// reports shows instructions GAOS did not write. It refuses the next
	// dispatch, the way blueprint-drift refuses this one.
	RuleObservedDrift = "observed-drift"
	// RuleForeignWorkspace refuses a sync into a workspace that already exists on the gateway
	// but that this instance never provisioned: another GAOS instance may own it (D-122).
	RuleForeignWorkspace = "foreign-workspace"
)

// adoptedWorkspaces is GAOS_AIM_ADOPT_WORKSPACES: workspace ids the operator declares this
// instance's own although its record does not name them (a provisioning whose reply was lost, a
// restored database). Read on every call, so an adoption needs only a restart (D-122).
func adoptedWorkspaces() map[string]bool {
	out := map[string]bool{}
	for _, id := range strings.Split(os.Getenv("GAOS_AIM_ADOPT_WORKSPACES"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = true
		}
	}
	return out
}

// errDigestMismatch: the worker holds other files than the ones it was just given.
var errDigestMismatch = errors.New("the worker does not hold what it was given")

// errForeignWorkspace: the workspace exists on the gateway and this instance never provisioned it.
var errForeignWorkspace = errors.New("the workspace already exists on ai-manager and this GAOS instance never provisioned it: another instance on the same ai-manager may own it; give this instance its own GAOS_AIM_TENANT, or remove that folder if it is this instance's own (D-122)")

// newWorkspaceSyncer is the gateway's refusing sync for a workspace this instance never provisioned.
type newWorkspaceSyncer interface {
	SyncNewWorkspace(ctx context.Context, vendor, workspaceID string, files []BlueprintFile) (string, bool, error)
}

// ownsWorkspace reports whether this instance provisioned the product workspace target: its
// record names it, or (a record from before ids were kept) it has synced a version into the
// product's workspace on some vendor. Two instances on one ai-manager with the same tenant derive
// the same ids for products with the same id; the record is what says which one provisioned it.
func ownsWorkspace(cp WorkspaceCopy, target string, vendors []string) bool {
	if adoptedWorkspaces()[target] {
		return true
	}
	if cp.ID != "" {
		return cp.ID == target
	}
	for _, v := range vendors {
		if cp.Holds(v).Version > 0 {
			return true
		}
	}
	return false
}

// WorkspaceDigest implements WorkspaceGateway for ai-manager.
func (a *AIMAdapter) WorkspaceDigest(ctx context.Context, vendor, id string) (string, error) {
	cl, _, err := a.activeClient(ctx, false)
	if err != nil {
		return "", err
	}
	m, err := cl.Files(ctx, vendor, id)
	return m.Digest, err
}

// SyncWorkspace implements WorkspaceGateway for ai-manager. Provision when the
// worker has never heard of the workspace; otherwise replace its files
// (prune, guarded by if_match) unless it already holds this digest.
func (a *AIMAdapter) SyncWorkspace(ctx context.Context, vendor, id string, files []BlueprintFile) (string, bool, error) {
	return a.syncWorkspace(ctx, vendor, id, files, false)
}

// SyncNewWorkspace is SyncWorkspace for a workspace this instance has never provisioned: one
// that already exists on the worker, whole or on some pool members, is refused with
// errForeignWorkspace and left untouched (D-122).
func (a *AIMAdapter) SyncNewWorkspace(ctx context.Context, vendor, id string, files []BlueprintFile) (string, bool, error) {
	return a.syncWorkspace(ctx, vendor, id, files, true)
}

func (a *AIMAdapter) syncWorkspace(ctx context.Context, vendor, id string, files []BlueprintFile, fresh bool) (string, bool, error) {
	cl, _, err := a.activeClient(ctx, false)
	if err != nil {
		return "", false, err
	}
	want := BlueprintDigest(files)
	wire := make([]WorkspaceFile, len(files))
	for i, f := range files {
		wire[i] = WorkspaceFile{Path: f.Path, Content: f.Content}
	}
	cur, err := cl.Files(ctx, vendor, id)
	// A workspace this instance never provisioned that exists -- whole, or on some members of a
	// pool -- may be another instance's: refuse rather than overwrite (D-122).
	if fresh && (err == nil || errors.Is(err, ErrPoolDisagrees)) {
		return "", false, fmt.Errorf("%w: %s", errForeignWorkspace, id)
	}
	provisioned := false
	switch {
	case errors.Is(err, ErrNotProvisioned):
		cur, err = cl.Provision(ctx, vendor, id, wire)
		provisioned = true
	case errors.Is(err, ErrPoolDisagrees):
		if _, err = cl.Provision(ctx, vendor, id, wire); err == nil {
			cur, err = cl.PutFiles(ctx, vendor, id, wire, true, "")
		}
	case err == nil && cur.Digest != want:
		cur, err = cl.PutFiles(ctx, vendor, id, wire, true, cur.Digest)
	}
	if err != nil {
		return "", provisioned, err
	}
	if cur.Digest != want {
		return cur.Digest, provisioned, fmt.Errorf("%w: the workspace %s reports digest %s after the sync, and the published version is %s", errDigestMismatch, id, cur.Digest, want)
	}
	return cur.Digest, provisioned, nil
}

// screenBlueprintFiles screens the published files, the way every path that
// writes them to a workspace must (BR-32). One place, so the product's
// workspace and the reviewer's cannot drift apart in what they are given.
func (s *MemStore) screenBlueprintFiles(deskID string, files []BlueprintFile) *EgressVerdict {
	s.mu.RLock()
	pol, tgt := s.egress, s.egressTargetLocked()
	s.mu.RUnlock()
	return screenFilesFor(pol, tgt, deskID, files)
}

// screenFilesFor is screenBlueprintFiles for a target the caller chose.
func screenFilesFor(pol EgressPolicy, tgt Target, deskID string, files []BlueprintFile) *EgressVerdict {
	parts := make([]PacketPart, len(files))
	for i, f := range files {
		parts[i] = PacketPart{Path: f.Path, Kind: KindRules, Body: f.Content}
	}
	if _, verdict, err := Screen(pol, tgt, Packet{TaskID: "blueprint", DeskID: deskID, Parts: parts}); err != nil {
		return &EgressVerdict{Rule: RuleEgressBlueprint, Reason: verdict.Reason}
	}
	return nil
}

// syncedWorkspace is what one vendor's copy of one workspace holds after a
// sync.
type syncedWorkspace struct {
	vendor, digest string
	provisioned    bool
}

// syncWorkspaceTo writes the files to one workspace id, on every vendor the
// product's policy uses (M16), and reports what each holds.
//
// One place, so the product's workspace and the reviewer's cannot drift apart
// in how they are written or how they are checked. A vendor that fails does
// not undo one that succeeded: what each holds is a fact about that vendor.
func (s *MemStore) syncWorkspaceTo(ctx context.Context, wsID string, files []BlueprintFile, vendors []string, fresh ...bool) ([]syncedWorkspace, []string, error) {
	gw, ok := s.adapter.(WorkspaceGateway)
	if !ok {
		return nil, nil, nil
	}
	var done []syncedWorkspace
	var failed []string
	var firstErr error
	sync := gw.SyncWorkspace
	if len(fresh) > 0 && fresh[0] {
		if ns, ok := gw.(newWorkspaceSyncer); ok {
			sync = ns.SyncNewWorkspace // D-122: never write into a workspace another instance may own
		}
	}
	for _, v := range vendors {
		digest, provisioned, err := sync(ctx, v, wsID, files)
		if errors.Is(err, errForeignWorkspace) {
			// Stop here, but keep what this sync already provisioned on the vendors before.
			return done, append(failed, fmt.Sprintf("%s: %v", vendorLabel(v), err)), err
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			failed = append(failed, fmt.Sprintf("%s: %v", vendorLabel(v), err))
			continue
		}
		done = append(done, syncedWorkspace{v, digest, provisioned})
	}
	return done, failed, firstErr
}

// SyncBlueprint writes the product's latest published Blueprint into its
// workspace. The files are screened first — they reach the model on every
// turn, so the sync is a dispatch path and BR-32 applies (T-154). Network
// calls happen outside the store's lock.
func (s *MemStore) SyncBlueprint(ctx context.Context, id string) (Result, error) {
	s.mu.RLock()
	gw, isGateway := s.adapter.(WorkspaceGateway)
	m := s.masterPtr(id)
	var v BlueprintVersion
	var has bool
	if m != nil {
		v, has = m.Blueprint.Latest()
	}
	var vendors []string
	if m != nil {
		vendors = s.workspaceVendorsLocked(m)
	}
	s.mu.RUnlock()
	switch {
	case m == nil:
		return Result{}, ErrNotFound
	case !isGateway:
		return Result{}, reject("No gateway is configured (GAOS_MODEL_MODE=aimanager), so there is no workspace to sync to.")
	case !has:
		return Result{}, reject("Publish the Blueprint first; only a published version is written to the workspace.")
	}

	if verdict := s.screenBlueprintFiles(id, v.Files); verdict != nil {
		reason := fmt.Sprintf("Blueprint v%d was not written to the workspace: %s", v.N, verdict.Reason)
		s.mu.Lock()
		e := s.emit(DispatchRefused, id, reason, KindFail, EventPayload{Reason: reason, Rule: RuleEgressBlueprint, Version: v.N, Digest: v.Digest})
		r := s.result(reason, e)
		s.mu.Unlock()
		// A refusal is a state change the timeline must show (L-5), so it is a
		// Result with its event and no error -- as DispatchTask answers one.
		// An error would make ArcadeStore drop the event it already emitted.
		return r, nil
	}

	// Every vendor the policy dispatches to holds its own copy (M16). One
	// that fails does not undo one that succeeded: what each holds is a fact
	// about that vendor, and the gate below asks each of them.
	//
	// And every product has TWO workspaces (M17.5, D-071): the one its own
	// turns run in, and the one its reviews run in. Both hold the published
	// Blueprint whole, so both are synced here — and the reviewer's is reset
	// again before every review turn.
	wsID := gw.WorkspaceFor(id)
	reviewID := gw.ReviewWorkspaceFor(id)
	// D-122: each workspace is written as this instance's own only when its record says so (the
	// reviewer copy follows the product's own workspace).
	s.mu.RLock()
	mainFresh, reviewFresh := false, false
	if m := s.masterPtr(id); m != nil {
		mainFresh = !ownsWorkspace(m.Workspace.WorkspaceCopy, wsID, vendors)
		reviewFresh = mainFresh && m.Workspace.Review.ID != reviewID && !adoptedWorkspaces()[reviewID]
	}
	s.mu.RUnlock()
	var foreign error
	type synced struct {
		vendor, digest string
		provisioned    bool
		wsID           string
		review         bool
	}
	var done []synced
	var failed, reviewFailed []string
	var firstErr error
	for _, ws := range []struct {
		id     string
		review bool
		fresh  bool
	}{{wsID, false, mainFresh}, {reviewID, true, reviewFresh}} {
		syncedHere, failedHere, err := s.syncWorkspaceTo(ctx, ws.id, v.Files, vendors, ws.fresh)
		for _, x := range syncedHere {
			done = append(done, synced{x.vendor, x.digest, x.provisioned, ws.id, ws.review})
		}
		if errors.Is(err, errForeignWorkspace) { // D-122: nothing more is written; what was, is recorded
			foreign = err
			break
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if ws.review {
			reviewFailed = failedHere
		} else {
			failed = failedHere
		}
	}
	if foreign != nil {
		reason := fmt.Sprintf("Blueprint v%d was not written: %v", v.N, foreign)
		s.mu.Lock()
		if m := s.masterPtr(id); m != nil {
			for _, d := range done { // what this sync provisioned before the refusal stays this instance's own
				cp := &m.Workspace.WorkspaceCopy
				if d.review {
					cp = &m.Workspace.Review
				}
				cp.ID = d.wsID
				cp.setHolds(d.vendor, WorkspaceSync{Version: v.N, Digest: d.digest, At: time.Now().Unix()})
			}
		}
		e := s.emit(DispatchRefused, id, reason, KindFail, EventPayload{Reason: reason, Rule: RuleForeignWorkspace, Version: v.N, Digest: v.Digest})
		r := s.result(reason, e)
		s.mu.Unlock()
		// A refusal is a state change the timeline must show (L-5): a Result, not an error.
		return r, nil
	}
	if len(done) == 0 {
		return Result{}, firstErr
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	m = s.masterPtr(id)
	if m == nil {
		return Result{}, ErrNotFound
	}
	now := time.Now().Unix()
	var ev []Event
	only := len(vendors) == 1 && vendors[0] == VendorClaude // the message every product had before M16
	for _, d := range done {
		on := ""
		if !only {
			on = " on " + vendorLabel(d.vendor)
		}
		// The copy this workspace's record is written to: the product's own,
		// or the reviewer's (M17.5).
		cp := &m.Workspace.WorkspaceCopy
		which := "workspace"
		if d.review {
			cp = &m.Workspace.Review
			which = "reviewer workspace"
		}
		if cp.ID == "" || d.provisioned {
			cp.ID, cp.ProvisionedAt = d.wsID, now
			ev = append(ev, s.emit(WorkspaceProvisioned, id, fmt.Sprintf("%s: %s %s provisioned%s", s.productName(id), which, d.wsID, on), KindInfo, EventPayload{}))
		}
		cp.setHolds(d.vendor, WorkspaceSync{Version: v.N, Digest: d.digest, At: now})
		ev = append(ev, s.emit(BlueprintSynced, id, fmt.Sprintf("%s: blueprint v%d is in %s%s", s.productName(id), v.N, d.wsID, on), KindKnow,
			EventPayload{Version: v.N, Digest: d.digest}))
	}
	if _, drift := s.blueprintGate(id); drift == nil {
		ev = append(ev, s.releaseDriftLocked(id)...)
	}
	var on []string
	for _, d := range done {
		if !d.review {
			on = append(on, vendorLabel(d.vendor))
		}
	}
	r := s.result(syncToast(v.N, wsID, on, only, failed, reviewFailed), ev...)
	c := m.Clone()
	r.Master = &c
	return r, nil
}

// syncToast says what a sync did, each vendor once. A sync writes two
// workspaces per vendor (M17.5): on names the vendors whose product workspace
// was written, and a failure both workspaces share is said once.
func syncToast(version int, wsID string, on []string, only bool, failed, reviewFailed []string) string {
	toast := fmt.Sprintf("Blueprint version %d is in the workspace %s", version, wsID)
	switch {
	case len(on) == 0:
		toast = fmt.Sprintf("Blueprint version %d is only in the reviewer workspace, not in %s", version, wsID)
	case !only:
		toast += " on " + strings.Join(on, " and ")
	}
	toast += "."
	all := slices.Clone(failed)
	for _, f := range reviewFailed {
		if !slices.Contains(failed, f) {
			all = append(all, "reviewer workspace on "+f)
		}
	}
	if len(all) > 0 {
		toast += " Not synced — " + strings.Join(all, "; ")
	}
	return toast
}

// blueprintGate is BR-39 at dispatch: through a workspace gateway, a product
// with a published Blueprint dispatches only when its workspace holds the
// latest version. It returns the version the attempt pins (0 when there is
// nothing to pin) and, on drift, the refusal verdict. Caller holds s.mu.
func (s *MemStore) blueprintGate(deskID string) (int, *EgressVerdict) {
	if _, ok := s.adapter.(WorkspaceGateway); !ok {
		return 0, nil
	}
	m := s.masterPtr(deskID)
	if m == nil {
		return 0, nil
	}
	v, ok := m.Blueprint.Latest()
	if !ok {
		return 0, nil
	}
	// Every vendor the active profile chain (or product policy) dispatches to,
	// because any of the product's tasks may be the next one dispatched to it (M16).
	for _, vendor := range s.workspaceVendorsLocked(m) {
		h := m.Workspace.Holds(vendor)
		if h.Digest == v.Digest {
			continue
		}
		held := "no Blueprint"
		if h.Version > 0 {
			held = fmt.Sprintf("version %d", h.Version)
		}
		where := "the workspace"
		if vendor != VendorClaude {
			where = "the workspace on " + vendorLabel(vendor)
		}
		return 0, &EgressVerdict{Rule: RuleBlueprintDrift, Reason: fmt.Sprintf(
			"%s holds %s and Blueprint version %d is published; sync it before dispatching (BR-39)", where, held, v.N)}
	}
	return v.N, nil
}

// releaseDriftLocked puts back to READY the tasks a drift refusal blocked, now
// that the workspace holds the published version. Only drift: a task an egress
// refusal blocked stays blocked, because syncing the Blueprint fixes nothing
// about its packet. Caller holds s.mu.
func (s *MemStore) releaseDriftLocked(deskID string) []Event {
	i := s.deskIdxByID(deskID)
	if i < 0 || !strings.Contains(s.desks[i].BlockReason, "(BR-39)") {
		return nil
	}
	// One TaskMoved per task released (T-164), then the desk-level TaskResumed.
	var ev []Event
	for j := range s.tasks {
		// A Blueprint sync releases what drift blocked, not what only an
		// operator's decision may release: the design gate's verdict and hold
		// (D-084), and a QA-added card (BR-54).
		if s.tasks[j].DeskID == deskID && s.tasks[j].Status == StatusBlocked && !operatorHolds(s.tasks[j].BlockReason) {
			if m, ok := s.moveTaskLocked(s.tasks[j].ID, StatusReady, MoveDriftRelease); ok {
				ev = append(ev, m)
				// A reason on a BLOCKED card belongs to the block it is in (D-084): the release
				// ends that block, and its reason with it, as an operator's unblock does.
				if !strings.HasPrefix(s.tasks[j].BlockReason, plannedReasonPrefix) {
					s.tasks[j].BlockReason = ""
				}
			}
		}
	}
	dk := &s.desks[i]
	dk.BlockReason = ""
	_ = s.setState(dk, StateIdle)
	return append(ev, s.emit(TaskResumed, deskID, fmt.Sprintf("%d task(s) released: the workspace now holds the published Blueprint", len(ev)),
		KindInfo, EventPayload{Rule: RuleRequeued})) // the fold makes the desk idle, as above
}

// ---------------------------------------------------------------- after the turn

// ObservedContext is what the worker reports its workspace offered Claude Code
// for the turn: ai-manager's metadata.context.workspace, names and sizes only.
// ClaudeMD paths are the worker's own, absolute; Kind is project (the
// workspace's CLAUDE.md), local (CLAUDE.local.md), dot-claude
// (.claude/CLAUDE.md) or parent (a CLAUDE.md in a folder above). Rules are
// .claude/rules entries relative to that folder, without ".md".
type ObservedContext struct {
	ClaudeMD []ObservedFile `json:"claude_md"`
	Rules    []string       `json:"rules"`
	Agents   []string       `json:"agents"`
	Skills   []string       `json:"skills"`
	Commands []string       `json:"commands"`
}

// ObservedFile is one instruction file the worker found.
type ObservedFile struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Kind  string `json:"kind"`
}

// observedDrift compares what the worker reports with the version the attempt
// pinned (BR-39, blueprint.html "After the turn"). A Blueprint writes exactly
// one CLAUDE.md, the workspace's own, and its rules; anything else that
// instructs the model -- a CLAUDE.md of any other kind, a rule GAOS did not
// render, an agent, a skill, a command -- is an instruction GAOS did not write,
// and a rule it did render that is missing is drift too. Pure; "" is no drift,
// and so is a reply that reported no context, which leaves nothing to judge.
//
// checkout is the workspace of a repository task, "" for any other turn. Such a turn runs in the
// checkout below the workspace, so the worker calls the workspace's CLAUDE.md a parent's and lists
// the checkout's rules, not the workspace's. That one parent file is GAOS's own when it is in that
// workspace and has the size GAOS wrote; the rules are left to the digest, which covers them.
func observedDrift(v BlueprintVersion, o *ObservedContext, checkout string) string {
	if o == nil {
		return ""
	}
	want := map[string]bool{}
	var index *BlueprintFile
	for i, f := range v.Files {
		if f.Path == "CLAUDE.md" {
			index = &v.Files[i]
			continue
		}
		want[strings.TrimSuffix(strings.TrimPrefix(f.Path, ".claude/rules/"), ".md")] = true
	}
	sawIndex := false
	for _, f := range o.ClaudeMD {
		own := f.Kind == "project"
		if checkout != "" {
			own = f.Kind == "parent" && path.Base(f.Path) == "CLAUDE.md" && path.Base(path.Dir(f.Path)) == checkout
		}
		if !own {
			return fmt.Sprintf("the worker loaded %s (%s), an instruction file the Blueprint did not write", f.Path, f.Kind)
		}
		sawIndex = true
		if index != nil && f.Bytes != int64(index.Bytes) {
			return fmt.Sprintf("the workspace's CLAUDE.md is %d bytes and Blueprint version %d wrote %d", f.Bytes, v.N, index.Bytes)
		}
	}
	if index != nil && !sawIndex {
		return fmt.Sprintf("the worker found no CLAUDE.md, and Blueprint version %d wrote one", v.N)
	}
	seen := map[string]bool{}
	for _, r := range o.Rules {
		if !want[r] {
			return fmt.Sprintf("the worker loaded the rule %s, which Blueprint version %d did not write", r, v.N)
		}
		seen[r] = true
	}
	var missing []string
	for r := range want {
		if !seen[r] {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 && checkout == "" {
		sort.Strings(missing)
		return fmt.Sprintf("the worker did not load the rule(s) %s that Blueprint version %d wrote", strings.Join(missing, ", "), v.N)
	}
	for kind, names := range map[string][]string{"agent": o.Agents, "skill": o.Skills, "command": o.Commands} {
		if len(names) > 0 {
			return fmt.Sprintf("the worker offered the %s %s, which the Blueprint did not write", kind, names[0])
		}
	}
	return ""
}

// checkAfterTurn is BR-39's second half (T-156). Once a run has finished, the
// workspace is asked for its digest again -- the only way to see a model that
// rewrote its own CLAUDE.md during the turn -- and the context the worker
// reported is compared with the pinned version. Either kind of drift leaves the
// work's own outcome alone (it is judged like any other attempt) and refuses
// the NEXT dispatch: the workspace record stops matching the published digest,
// the desk is blocked with a BR-39 reason a sync releases, and a
// DispatchRefused with rule observed-drift says why. Detected, not prevented
// (R-14). The network call happens outside the store's lock.
func (s *MemStore) checkAfterTurn(ctx context.Context, deskID, runID string, att Attempt) {
	s.mu.RLock()
	gw, isGateway := s.adapter.(WorkspaceGateway)
	pin, vendor := 0, VendorClaude
	repositoryTask := "" // the repository card the run was of, "" for any other
	for _, r := range s.runs {
		if r.ID == runID {
			pin, vendor = r.BlueprintVersion, runVendor(r)
			if t := s.taskByIDLocked(r.TaskID); t != nil && strings.HasPrefix(t.DedupKey, repositoryTaskPrefix) {
				repositoryTask = t.ID
			}
		}
	}
	worker := "" // the light worker it ran on (D-149)
	for i := range s.runs {
		if r := &s.runs[i]; r.ID == runID && s.onLightWorkerLocked(r) {
			worker = r.Provider
		}
	}
	var v BlueprintVersion
	wsID := ""
	if m := s.masterPtr(deskID); m != nil && pin > 0 {
		for _, bv := range m.Blueprint.Versions {
			if bv.N == pin {
				v = bv
			}
		}
		// The workspace the RUN used (M17.5): a review ran in the product's
		// reviewer workspace, and the drift must be looked for there. A run
		// recorded before M17.5 carries none, and ran in the product's own.
		wsID = s.runWorkspace(runID)
		if wsID == "" {
			wsID = m.Workspace.ID
		}
	}
	s.mu.RUnlock()
	if !isGateway || v.N == 0 {
		return
	}

	why, digest := "", ""
	if wsID != "" {
		// A worker that cannot be asked is not evidence of drift; the next
		// sync or the next turn asks again.
		if d, err := gw.WorkspaceDigest(ctx, vendor, wsID); err == nil && d != v.Digest {
			on := ""
			if vendor != VendorClaude {
				on = " on " + vendorLabel(vendor)
			}
			why, digest = fmt.Sprintf("the workspace %s%s reports digest %s after run %s, which ran under Blueprint version %d", wsID, on, d, runID, v.N), d
		}
	}
	if why == "" {
		checkout := ""
		if repositoryTask != "" {
			checkout = wsID
		}
		why = observedDrift(v, att.Observed, checkout)
	}
	if why == "" {
		return
	}
	if isRunWorkspace(wsID) {
		// No later card uses the folder, so nothing is refused: it is said, and that is all (D-146).
		text := fmt.Sprintf("run %s changed its own instructions; its workspace %s is not used again: %s", runID, wsID, why)
		if worker != "" {
			// The machine loaded or holds something it was not given: it gets no card for an hour.
			text = fmt.Sprintf("run %s changed its own instructions; its workspace %s on %s is not used again, and that light worker gets no card for %d minutes: %s",
				runID, wsID, worker, int(restLong/time.Minute), why)
			s.restFor(worker, restLong, why)
		}
		log.Printf("blueprint: %s", capRunes(text, 400))
		s.mu.Lock()
		if i := s.deskIdxByID(deskID); i >= 0 {
			s.log(&s.desks[i], "blueprint: "+text, "y")
		}
		e := s.emit(WorkspaceProvisioned, deskID, text, KindWarn, EventPayload{Reason: why, Rule: RuleObservedDrift, Version: v.N, Digest: digest})
		s.mu.Unlock()
		s.publish(e)
		return
	}
	if repositoryTask != "" {
		s.repositoryTaskDrifted(deskID, repositoryTask, runID, wsID, why, digest, v.N)
		return
	}
	reason := why + "; the next dispatch is refused until the Blueprint is synced (BR-39)"

	s.mu.Lock()
	if m := s.masterPtr(deskID); m != nil {
		// The drift belongs to the folder the run touched (M17.5): a
		// reviewer's turn must not mark the author's workspace drifted, or
		// the author is refused a dispatch for the reviewer's behaviour.
		cp := &m.Workspace.WorkspaceCopy
		if m.Workspace.Review.ID != "" && wsID == m.Workspace.Review.ID {
			cp = &m.Workspace.Review
		}
		h := cp.Holds(vendor)
		h.Digest = digest // no longer the published one, so blueprintGate refuses
		cp.setHolds(vendor, h)
	}
	var e Event
	if i := s.deskIdxByID(deskID); i >= 0 {
		dk := &s.desks[i]
		if dk.State == StateBlocked || s.setState(dk, StateBlocked) == nil {
			dk.BlockReason = reason
		}
		s.log(dk, "blueprint: "+reason, "r")
	}
	e = s.emit(DispatchRefused, deskID, reason, KindFail, EventPayload{Reason: reason, Rule: RuleObservedDrift, Version: v.N, Digest: digest})
	s.mu.Unlock()
	s.publish(e)
}

// repositoryTaskDrifted records drift in a repository task's own workspace. No other card uses that
// folder and every turn of the card writes the Blueprint into it again, so the product stays open
// (D-154). A card that would run again waits for the operator; one with a delivered outcome keeps it.
func (s *MemStore) repositoryTaskDrifted(deskID, taskID, runID, wsID, why, digest string, version int) {
	text := fmt.Sprintf("run %s of %s changed its instructions in its own workspace %s: %s", runID, taskID, wsID, why)
	s.mu.Lock()
	var ev []Event
	if t := s.taskByIDLocked(taskID); t != nil && t.Status == StatusReady {
		if m, ok := s.moveTaskLocked(taskID, StatusBlocked, MoveRefused); ok {
			text += "; the card is blocked, and may run again once it is unblocked"
			t.BlockReason = why
			ev = append(ev, m)
		}
	}
	if i := s.deskIdxByID(deskID); i >= 0 {
		s.log(&s.desks[i], "blueprint: "+text, "y")
	}
	ev = append(ev, s.emit(WorkspaceProvisioned, deskID, text, KindWarn, EventPayload{Reason: why, Rule: RuleObservedDrift, Version: version, Digest: digest}))
	s.mu.Unlock()
	log.Printf("blueprint: %s", capRunes(text, 400))
	s.publish(ev...)
}
