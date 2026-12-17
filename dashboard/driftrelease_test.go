package main

import (
	"sort"
	"strings"
	"testing"
)

// A Blueprint sync releases what drift blocked, and nothing else. On 2026-12-04 a sync released five
// defect cards that were blocked "autofix-not-easy" for a person to move: they went to READY and kept
// the stale reason. Every reason of the auto-fix family belongs to a person, so every one stays.
func TestADriftReleaseLeavesEveryAutoFixBlockAndClearsTheReasonOfWhatItReleases(t *testing.T) {
	s, _, id := publishedStore(t)

	seen := map[string]bool{}
	for _, r := range []string{BlockNotEasy, BlockNoRepo, BlockSearchFailed, BlockSuperseded, BlockBaseNotAllowed,
		BlockLimits, BlockEgress, BlockCISecrets, BlockBranchExists, BlockBaseMoved, BlockUnreadable, BlockDraftUnsupported} {
		seen[r] = true
	}
	for r := range afBlockWords { // the reasons the Auto-fix page explains: a new one is covered too
		if strings.HasPrefix(r, "autofix-") {
			seen[r] = true
		}
	}
	var reasons []string
	for r := range seen {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)

	s.mu.Lock()
	for i, r := range reasons {
		s.tasks = append(s.tasks, TaskRecord{ID: "t-af-" + itoa(i), DeskID: id, Status: StatusBlocked, BlockReason: r})
	}
	s.tasks = append(s.tasks, TaskRecord{ID: "t-drift", DeskID: id, Status: StatusBlocked, BlockReason: "the workspace was not synced"})
	s.desks[s.deskIdxByID(id)].BlockReason = "the workspace does not hold the published Blueprint (BR-39)"
	s.releaseDriftLocked(id)
	got := map[string]TaskRecord{}
	for _, tk := range s.tasks {
		got[tk.ID] = tk
	}
	s.mu.Unlock()

	for i, r := range reasons {
		tk := got["t-af-"+itoa(i)]
		if tk.Status != StatusBlocked || tk.BlockReason != r {
			t.Errorf("after a drift release the card blocked %q is %s with reason %q; want it BLOCKED with its reason, a person's to release", r, tk.Status, tk.BlockReason)
		}
	}
	if d := got["t-drift"]; d.Status != StatusReady || d.BlockReason != "" {
		t.Errorf("after a drift release the drift-blocked card is %s with reason %q; want READY with no reason", d.Status, d.BlockReason)
	}
}
