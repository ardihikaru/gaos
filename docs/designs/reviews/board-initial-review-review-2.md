# board-initial-review, review 2: critic (revision 1)

The premise holds: the labels and the filter already exist, and reusing the Review now route is sound. The trimming, the label order and the button's scope are wrong or undecided.

### The table never gets trimmed, so non-admins see the button there - Severity: Major
- Affected scope: §3.1, third bullet; condition 1; TC-1496
- Finding and rationale: The design says `trimUnitMoves` "already runs for every paged answer".
  - It runs only over `page.Columns` (`dashboard/board_view.go:229`, `:370-375`). In table view the cards are in `p.Rows`, and the columns carry none (`dashboard/board_page.go:576-601`, `board_view.go:165`). Following the design leaves `ReviewRef` set on every table row for every viewer.
  - `handleSendBack` also returns a `BoardCard` as JSON with no trim (`dashboard/handlers_board.go:173-174`), and the design does not name it.
  - The server still answers 403, so this exposes a dead button, not a paid run.
- Recommendation: Trim `page.Columns` and `page.Rows` in `buildBoardView`, and trim in `handleBoardPaged`, `handleMoveCard` and `handleSendBack`. List all four in the design.

### Replay has a test but no mechanism - Severity: Major
- Affected scope: §2 conditions table; §3.1; TC-1496
- Finding and rationale: TC-1496 asserts "the replay has none". No condition covers replay, and `trimReviewStart(admin, cards)` takes no replay input. `requestAdmin` checks only the account (`board_view.go:378-381`). Replay is known only through `s.mut(r)` (`dashboard/main.go:185-190`), which `reviewDesk` reads explicitly (`reviewnow.go:60-63`). As designed, an admin in replay sees the button.
- Recommendation: Add replay as a condition, and state where it is read and passed to the trim.

### Writing the label before `restartReview` can hide the button with nothing started - Severity: Major
- Affected scope: §3.3, second bullet; condition 4
- Finding and rationale: The label is written before `restartReview`, which can still refuse because the forge or the policy catalog is unreadable (`reviewnow.go:513-542`). It can also find the review already posted.
  - After such a refusal the row holds the label (`NoteAddedLabels`, `ailabels.go:247-261`), so condition 4 removes the button. The toast says "try again in a minute", but the Board no longer offers it.
  - The same dead end follows "planned but has not started" and "blocked" (`reviewnow.go:623-628`).
- Recommendation: Write the label only after `restartReview` returns a toast that means started or planned. Say how the operator retries from the Board after a start that failed.

### A labelled pull request that was never reviewed has no button, and the design does not say so - Severity: Major
- Affected scope: §2, condition 4 and "So a pull request that was reviewed, is being reviewed, or whose review card was canceled has no button"
- Finding and rationale: That list is incomplete. An open pull request whose label is present, but whose review failed, is blocked or was never planned, also has no button. If a person adds `ai-initial-review` on GitHub, GAOS starts nothing, because only the re-review labels trigger (`prflow.go:647-651`). The label then suppresses the one Board control that would start the review.
- Recommendation: Either drop condition 4 and rely on condition 6, or keep it and state this limit with the alternative path (Pull requests page or card move).

### The button also appears for re-reviews, where it never adds the label - Severity: Major
- Affected scope: §2 conditions 4 and 6, tooltip; §3.3 "when the card is of round 1"
- Finding and rationale: `startRefusal` returns "" when the latest card is a pending, failed or blocked round 2 or 3 (`reviewoutcome.go:134-136`, `:193-211`). If the label is absent, the button shows and promises "Adds ai-initial-review". The click restarts the re-review, and §3.3 skips the label because the round is not 1. §7 lists re-review labels as a non-goal, so this is an unplanned action under a wrong name.
- Recommendation: Add a condition that there is no reviewer card or the latest one is round 1, and test it in TC-1495.

### GitLab pull requests get a promise GAOS cannot keep - Severity: Major
- Affected scope: §2 conditions and tooltip; §2 "the label is on the card, and the button is gone"
- Finding and rationale: `aiLabeler.write` returns false for any forge but GitHub (`ailabels.go:182`). A GitLab row therefore never holds the label and always passes condition 4, so its tooltip is false. No condition names the forge. On GitHub, a failed write pauses the repository's labels for an hour (`ailabels.go:198-201`), and the toast still says only "started".
- Recommendation: Decide on GitLab: hide the button, or show it with a tooltip that does not mention the label. State what the operator sees when the label write fails.

### The business rule that lists where Review now lives is not updated - Severity: Major
- Affected scope: §5 Docs
- Finding and rationale: BR-56 allows an admin's Review now "from its row or from its link" (`pustaka/docs/product/brd.html:1311`). The Board is a third place, and the BRD is not in the file list. The design also puts back a label a person removed. The poll deliberately does not do that (TC-1403, `qa-test-plan.html:1481`), so the exception belongs in the register.
- Recommendation: Add `brd.html` to §5 with the BR-56 amendment, and record the put-back rule in D-169.

### "The two other places" is a wrong count - Severity: Nit
- Affected scope: §3.3, second bullet
- Finding and rationale: `reviewNow` is also reached by reference (`reviewnow.go:340-365`) and by `startOwnReview` after GAOS opens a pull request (`reviewnow.go:221-255`), besides the Pull requests page and the notice. "A click is an explicit request" is not shown for `startOwnReview`.
- Recommendation: Name every caller, and say whether the label rule applies to each.

### The client refresh cites a mechanism the button cannot copy - Severity: Nit
- Affected scope: §3.3, first bullet
- Finding and rationale: `live.js:272` sets the private `refreshing` flag first (`live.js:271`), which marks the request as a refresh. A trigger from `board.js` lacks that flag and counts as an operator's filter change. The matching precedent is "Show more" (`board.js:1035`).
- Recommendation: Cite `board.js:1035`, and say whether the reload also runs after a refusal.

### No risks section, and one unanchored figure - Severity: Nit
- Affected scope: whole document; §2 "about ten seconds"
- Finding and rationale: Risks such as the spend per click, a shared limit of 10 starts a minute (`reviewnow.go:20`) and label-write failure are scattered or absent. "About ten seconds" has no source; the code's limit is 90 seconds (`reviewnow.go:21`).
- Recommendation: Add a short risks list, and label the duration as an assumption or cite a measurement.

The alternatives and non-goals are adequate. The single-card lookup by `pullRequestKey` is correct, and it avoids the `len(r.Labels) > 0` filter at `board_page.go:707`.

Counts: B=0 M=7 N=3
