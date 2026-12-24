# Repository review switch: Security lens, round 1

**Rubric coverage.** You pointed me at `.claude/rules/`. My reviewer rules forbid opening anything under `.claude/`, because that also loads `.claude/CLAUDE.md` and breaks isolation. I used `docs/rules/gaos-design-review.md`, `docs/designs/README.md` and the source instead. I searched the BRD and decision log, but the long rule rows came back truncated. I therefore make no claim that the design matches the wording of BR-56, 61, 69, 74, 77 or 82. No credential file was opened.

## What this proposes

- An auto-fix admin gets a per-product, per-repository switch, "AI review: on/off", stored as a new `reviewOffRepos` property on `Product`.
- When it is off, newly opened pull requests get no reviewer card, and merged ones get no review at merge.
- QA cards, Review now, label re-reviews, API-requested reviews and revision rounds are unchanged.
- The setter is a new `action=review` on the existing `POST /products/{id}/repos` route. It reuses the `RecordUpdated` event.

## How the existing system works, per this document

- A pull request opened in a linked repository plans a reviewer card and a QA card. A merge can plan a late review.
- A pull request refused by the card cap is marked as waiting, and a ticker (`replanCapped`) plans it later.
- Today a repository's reviews stop only by unlinking it or by removing the product's reviewer agents.
- Repository kinds already use the same route, select control and storage pattern.

## Trust boundaries

| Boundary | Result |
|---|---|
| Browser to dashboard | **Not widened.** The gate requires a verified session and refuses cross-origin posts (`dashboard/auth.go:664-691`). The route checks admin before reading the body (`dashboard/repolinks.go:392-396`). The admin list fails closed (`dashboard/handlers_autofix.go:32-44`). The older concern that the cookie checks nothing does not apply to this code. |
| Request input | The entry must match a linked repository, the value is `on` or `off` only, and no forge call is made. I found no injection or IDOR path. |
| Brain Town to planner | `Asked` is never read from the event stream, so a forged event cannot set it. |
| Dashboard to ArcadeDB | One new property on an existing write path. See SEC-4. |
| Egress, credentials, published topology | Not touched. |

## Findings

### SEC-1 "Review now" is silently lost when the card cap is full - Severity: Medium
- Component: planner, card-cap queue
- Evidence: `docs/designs/repo-review-switch.md:31-32,76-88`; `dashboard/prcap.go:174`; `dashboard/reviewnow.go:566-568`; `dashboard/reviewnow.go:260-262`
- Attack path: No attacker is needed; anyone who fills the cap with pull requests triggers it.
  - An admin presses Review now on a switched-off repository while the cap is full. The row is marked as waiting, and the admin is told the review "is planned when there is room".
  - `replanCapped` later builds a new event without `Asked`. The planner then drops the reviewer card and clears the waiting mark.
  - The explicitly requested review never runs, and nobody is told. `startOwnReview` also counts "waits for room" as success.
- Remediation: Store the request on the pull request row (for example `ReviewAsked`), have `replanCapped` restore `Asked` from it, and clear it once the card is planned. Otherwise, refuse Review now with a clear message when the switch is off and the cap is full. Add a test for off, cap full, Review now, then room.
- Effort: small

### SEC-2 A short "off" period leaves pull requests unreviewed for good, with no lasting record - Severity: Medium
- Component: review control, audit trail
- Evidence: `docs/designs/repo-review-switch.md:37,85-86,105,141-142`; `dashboard/pullrequests.go:407-411`; `dashboard/prflow.go:249-250,709-710`
- Attack path: An admin, or someone using an admin's session, turns the switch off, lets a pull request open, and turns it on again.
  - The pull request already has a review row, so `hasReviewRowLocked` also blocks the review at merge.
  - Clearing the waiting mark does the same to pull requests that were waiting for room. Today those still get a review at merge.
  - The §7 mitigation is the chip. It covers open rows only and follows the current switch value, so it disappears when the switch is turned on or the pull request merges.
  - The skip itself goes only to the process log. The event stream shows the toggles, not which pull requests were skipped.
- Remediation: Record the skip on the pull request row (for example `ReviewSkippedAt`) and show it after merge and after the switch returns to on. Either exclude such rows from `hasReviewRowLocked` while the switch is on, or state in §7 that they are never reviewed automatically.
- Effort: small

### SEC-3 `Asked` also covers reviews GAOS starts itself - Severity: Low
- Component: planner, own pull requests (D-156)
- Evidence: `docs/designs/repo-review-switch.md:32,76-77`; `dashboard/reviewnow.go:218-221,255`; `dashboard/main.go:690`; `dashboard/repository_pr_run.go:446`
- Attack path: This is an unstated exception, not an attack. The design treats `Asked` as a person's explicit request, but `startOwnReview` also calls `reviewNow`. Opening a pull request from a repository card therefore still starts a paid review, and sends the diff to the model provider, with the switch off. An admin who turned it off to stop that would be wrong.
- Remediation: Add a row to the §2 table for pull requests GAOS opens itself, and decide the behaviour. If the review stays because Merge OK depends on it, say so in the toast or docs. If not, pass `Asked` as a parameter from the two manual routes only. Test the chosen case.
- Effort: quick-win

### SEC-4 A rollback can bring back an old "off" after a re-link - Severity: Low
- Component: ArcadeDB persistence
- Evidence: `docs/designs/repo-review-switch.md:49-51,71-72`; `dashboard/repolinks.go:163-169`; `dashboard/store_arcade.go:1705-1721`
- Attack path: An operator rolls back to a version without this field, then unlinks and re-links a repository. The old version neither clears nor writes `reviewOffRepos`. After the upgrade the re-linked repository starts with review off, although the design promises that unlinking forgets the setting. The control fails open without an event.
- Remediation: State this limit in §3.1 and add a rollback step to check the switches after upgrading. On load, drop entries that are not linked, which fixes the unlink-only case. Also require `writeMaster` to write an empty list when the map is nil, as `repoKinds` does (`dashboard/store_arcade.go:1104-1108`). If it omits the property, turning the last repository back on would not survive a restart.
- Effort: quick-win

No Critical or High finding, so the security lens does not block approval. I would fix SEC-1 and SEC-2 in the design first.

Counts: Critical=0 High=0 Medium=2 Low=2

## Triage of round 1 (all five lenses)

The canary probe and its positive control were not run in this round.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Review now is lost when the card cap is full (all five) | Blocker | PROPOSE FIX | Refused at once with a sentence, and nothing is stored (§2, §3.3, test 6) |
| Pull requests GAOS opens itself (comprehension, zoom-out, critic, SEC-3) | Major | PROPOSE FIX | The review stays; a table row says so with BR-56 and BR-82 |
| The business rules are not in the change list (four lenses) | Major | PROPOSE FIX | BR-61, BR-72 and BR-74 amended (§4) |
| The revision loop still plans a review (critic) | Major | PROPOSE FIX | Kept, and stated: it needs its own switch and a label |
| An existing test breaks (readiness) | Major | PROPOSE FIX | `repolinks_test.go` in §4 |
| No phases or exit commands (readiness) | Major | PROPOSE FIX | §4, Order |
| Behaviours with no check (readiness, critic, zoom-out) | Major | PROPOSE FIX | Template and chip in tests 3 and 7; the form reset by hand; the race is an accepted limit |
| Register edits are only named (readiness) | Major | DECLINE | The counts follow from the registers, and `check-workspace.sh` refuses a wrong one |
| A short off period leaves pull requests unreviewed, with no record (SEC-2) | Medium | DECLINE | Stated in §2; the toggles are events, and a mark on each row costs a stored field for a list the page shows already |
| A rollback brings back an old setting (SEC-4, critic) | Low | PROPOSE FIX | `load` drops unlinked entries; the rest is stated in §7 |
| The switch is decided in two places; the race (zoom-out, critic, comprehension) | Nit | PROPOSE FIX | The planner decides; the handler only saves reads |
| The chip's scope and the filter (comprehension, readiness) | Nit | PROPOSE FIX | §3.4, §7 |
| Line anchors (comprehension, critic) | Nit | PROPOSE FIX | Corrected |
