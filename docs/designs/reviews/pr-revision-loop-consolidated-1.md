# pr-revision-loop: round 1, all five lenses (consolidated)

The target was `docs/designs/pr-revision-loop.md` rev 1. Five zero-context reviewers read it in parallel:
comprehension, zoom-out, critic, readiness and security. The reviewers were never sent into
`.claude/`. This record condenses their findings. Each row names the lens or lenses that raised
the finding and its severity as given. The full reports were returned to the author's session.

| Lens | Counts |
|---|---|
| comprehension | B=2 M=11 N=9 |
| zoom-out | B=1 M=6 N=7 |
| critic | B=5 M=15 N=7 |
| readiness | B=2 M=14 N=7 |
| security | High=3 Medium=5 Low=5 (High maps to Blocker) |

## Triage (the author's, rev 2)

| Finding | Lenses | Severity | Disposition | Note |
|---|---|---|---|---|
| Case id `…#n@r<k>` breaks `reviewNumber`, so every round is refused at check point 1 | comp, zoom, critic, ready | Blocker | PROPOSE FIX | Case id is now `revise:r<k>:<owner/repo>#<n>`; number stays last (§4.1) |
| Crash after push: `run` refuses `review-base-moved` before adoption | comp, zoom, critic | Blocker | PROPOSE FIX | `runRevision` adopts first, by trailer and parent (§4.4 step 1) |
| `pushRevision` replaced the wrong range; shared tail (labels, draft line, `OpenFixPR`, `WaSent`) still runs | comp, critic, ready | Blocker/Major | PROPOSE FIX | Separate `runRevision`, `OpenRevision`, new `FixPR.reviseDone` (§4.4) |
| Revision FixPR makes the agent PR's merge "own-fix" and hides its row | comp, zoom, critic, ready, sec | Blocker/Major | PROPOSE FIX | `ownReviewFixLocked` and `reviewRowLocked` skip revisions (§4.4) |
| G2 fetch under the store lock | critic, comp, ready | Blocker/Major | PROPOSE FIX | `warmContexts` outside the lock; `apiContextReady` gate (§4.6) |
| BR-56, BR-61 and D-102 (3) contradicted, not amended | critic, comp, zoom, ready | Blocker/Major | PROPOSE FIX | §8 register text; COMMENT-only on agent PRs |
| SEC-1: association is not permission | sec | High | PROPOSE FIX | `collaboratorPermission` write+, empty association refused (§4.3) |
| SEC-2: CI-secrets check on the wrong branches | sec, comp, critic | High/Major | PROPOSE FIX | `ciSecretsRisk(wfs, head, base)` (§4.4 step 5) |
| SEC-3: marker unauthenticated, spoof suppresses review | sec, critic, ready | High/Major | PROPOSE FIX | Marker honoured only from `selfLogin`; strip, last-only; severity branch still runs on skip (§4.6) |
| SEC-4: `updateRef` breaks the "no ref update" invariant | sec | Medium | PROPOSE FIX | Client guards; TC-674/677 amended (§4.4 step 6, §8) |
| SEC-5 / agent-status self-reinforcing via revision FixPR | sec, comp, critic, ready, zoom | Major | PROPOSE FIX | Only non-revision `gaos/fix-` records count; no branch exception, operator adds `gaos/fix-*` (§3, §4.2) |
| SEC-6 merge flow skipped | sec | Medium | PROPOSE FIX | Same as own-fix row |
| SEC-7: marker leaks product id | sec | Medium | PROPOSE FIX | Opaque sha256 prefix of the card id |
| SEC-8: rate limit stalls the shared cursor; reads before filters | sec, critic | Medium/Major | PROPOSE FIX | Store-only step 0; 429 returns `flowDone` (§4.2) |
| Overlapping rounds; reviews lost mid-round | comp, zoom, critic, ready | Major | PROPOSE FIX | `round-open` refusal; from r2 candidates by id > last handled, not commit (§4.3) |
| Re-review key unknown to merge cancel, backfill and QA job | comp, zoom, critic | Major | PROPOSE FIX | `isReviewerJob`; merge cancels revisions (§4.5) |
| `resumeReviews` before hooks are wired; race with `Reconcile` | ready, critic, comp | Major | PROPOSE FIX | Started after `:524`; per-card claim (§4.6) |
| Reviews not pinned to the commit read | zoom | Major | PROPOSE FIX | `postReview` `commit_id` (§4.6) |
| Cap round plans and does not plan a re-review | ready, critic | Major | PROPOSE FIX | At k = cap: no re-review, cap comment (§4.4 step 8) |
| Push comment not idempotent | ready, critic | Major | PROPOSE FIX | Hash marker checked on comments; `reviseDone` set last |
| Drafts undecided | ready, zoom | Major | PROPOSE FIX | Non-draft unless GAOS-own; `PlanReReview` skips the draft refusal |
| ReviseCap=0 does not gate G3 / lowFix suppression | ready, zoom, critic | Major/Nit | PROPOSE FIX (doc) | G3 is the operator's decision 3, independent and stated in §4.7. lowFix suppression applies on agent PRs only. A separate G3 switch was declined: the autorun list is the switch |
| Chatty COMMENTED reviews; no no-op outcome | critic | Major | PROPOSE FIX | COMMENTED needs inline comments; empty plan means `revise-no-change` (§4.4 step 4) |
| GAOS high/critical does not stop a human-triggered round | critic | Major | PROPOSE FIX | `held` refusal (§4.2 step 3) |
| Loop depends on Brain Town echoing GAOS's own review | critic, comp | Major/Nit | PROPOSE FIX (doc) | Assumption A1, bot-login warning, live step 6; the direct-call fallback is listed in §11 |
| Re-request human reviewer / stale CHANGES_REQUESTED | critic | Major | DECLINE | Non-goal (§11). A person's stale review is theirs to clear |
| No phases, change list not exact, TC range open | ready, critic, zoom | Major/Nit | PROPOSE FIX | §6 phases, §7 exact paths, TC-916–TC-941 |
| Security lens / residual-risk section | comp, critic | Major | PROPOSE FIX | §9 risks and rollback |
| Every 422 mapped to base-moved | critic | Nit | PROPOSE FIX | `review-push-refused` |
| `ghReview` name clash | comp | Nit | PROPOSE FIX | `ghReviewRead` |
| Excerpt drops newest; paging inconsistent | critic | Nit | PROPOSE FIX | Newest first; both lists 100 and refuse when full |
| Withheld round silent / blocks others | critic, sec | Nit/Low | PROPOSE FIX | Drop only that review, mark it handled, notify |
| ReviseCap max not enforced | sec, ready | Low/Nit | PROPOSE FIX | 0–10 validated in the store and form |
| Comment token unnamed | sec, comp | Low/Nit | PROPOSE FIX | Write token |
| Pruned reply fails the resumed review | critic | Nit | PROPOSE FIX | Skip empty replies |
| Drifted line anchors; open-card cap misplaced; Drain overstatement; terms | all | Nit | PROPOSE FIX | Re-anchored; §1 terms |
| Existing guards (retarget, `closableFix`) not cited | zoom, sec, comp | Nit/Low | PROPOSE FIX | Cited in §4.4 |
| Shared budgets | zoom, comp, critic | Nit | PROPOSE FIX | §9 R6 |

No finding was contested. A second round was not run: the operator asked for the change end to end,
so the operator's approval of rev 2 stands in for it. That is the precedent of D-108.
