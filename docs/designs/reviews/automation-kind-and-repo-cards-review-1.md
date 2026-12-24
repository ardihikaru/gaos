# Review 1: automation-kind-and-repo-cards (four lenses, 2026-12-25)

Counts: readiness B=1 M=6 N=1 · zoom-out B=1 M=5 N=2 · critic B=2 M=5 N=2 · security Critical=0 High=1 Medium=2 Low=1.
The findings are summarised below; equal ones are one row. No canary probe and no positive control ran in this round.
The reviewers could not open `.claude/rules/`; they used `docs/rules/` and the BRD.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| A product created after the change has no desk and never gets a card (critic) | Blocker | PROPOSE FIX | `seatDeskLocked`, at creation and at start (§3.2 item 3) |
| "Once" against every start; irreversible cancel from a mutable setting (all four; SEC-1 High) | Blocker | PROPOSE FIX | The sweep reads no setting and only old keyless cards that never ran; nothing makes new ones |
| The sweep breaks started workflows (zoom-out) | Blocker | PROPOSE FIX | A workflow with active work is left whole |
| The sweep can run after `Reconcile`; it cancels security holds (critic, SEC-2) | Medium | PROPOSE FIX | Before `Reconcile`; BLOCKED only for two reasons; never a card with a run |
| Kept QA cards wait on a canceled review; the QA epic card is dead, BR-54 not amended (all) | Major | PROPOSE FIX | The epic card is retired openly, BR-54 amended |
| How canceled cards are saved (critic) | Major | PROPOSE FIX | The Result carries `Floor` |
| Two definitions of "automation repository" (critic, zoom-out) | Major | PROPOSE FIX | One predicate at every caller |
| The kind removes controls from a monorepo (SEC-3) | Medium | PROPOSE FIX | Refused by both setters, ignored by the predicate |
| `plan` of the seed: accepted or required (readiness, critic, zoom-out) | Major | PROPOSE FIX | Optional |
| `live-aim-run.sh` calls a deleted route (critic, readiness) | Major | PROPOSE FIX | §8 |
| The file list is incomplete; no phases (readiness) | Major | PROPOSE FIX | §8 |
| Keyed QA cards can still show no repository (zoom-out) | Major | PROPOSE FIX | Named as the exception in §6 and D-167 |
| An empty automation catalog attaches nothing (SEC-4) | Low | PROPOSE FIX | Wording corrected; the behaviour is that of every kind |
| Policy repository order; helper destinations; cost of a ready event | Nit | PROPOSE FIX | `policyReposFromEnv`; §6 |
