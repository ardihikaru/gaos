# Goldfish comprehension review: `re-review-labels.md`, revision 1

## What this proposes

1. **Labels.** One closed list of six GitHub labels goes in `ailabels.go`.
   - GAOS adds four: `ai-assisted` (unchanged), two that name the AI worker, and `ai-initial-review`.
   - Developers add two: `#1-re-review` asks for review round 2, and `#2-re-review` for round 3.
   - GAOS creates missing labels with colour and text and never removes one. The poll adds a missing `ai-initial-review` or `ai-automation-worker` once, unless a person took it off.
2. **Reading.** The poll stores which listed labels a pull request has now and which it ever had. A new Brain Town event, `pr.labeled`, is only a hint to look sooner.
3. **Running a round.** `reReview` picks the lowest requested round without a card. It checks the source gates, requires a commit newer than the last review, then calls `PlanRequestedReview`. That call returns an existing card, waits with a reason, or finishes the old card and plans the new one.
4. **Reviewer input.** From round 2 the packet carries GAOS's previous review as untrusted data, and the contract asks for each old point to be re-checked.
5. **Posting.** Each review gets a "Review k of 3" footer. A sufficiently clean round 2 or 3 carries a hidden clear mark. GAOS then dismisses its own older "Request changes" reviews, and approves nothing.
6. **Pages.** The board and the Pull requests page get a multi-label filter, a legend, coloured chips and re-review states. Review now can restart a failed later round.
7. **Setup.** A shell script creates the labels.

## How the existing system works, per this document

GAOS reviews a pull request once, on a reviewer card keyed by repository, number and job. A medium or worse finding can leave a "Request changes" block, which only a maintainer clears. Later rounds exist only inside the revision loop, which is off by default. Reviews carry a hidden marker, so GAOS recognises its own after a restart. Pull-request rows are polled every 5 minutes, then hourly, for up to 90 days. `ai-assisted` already changes behaviour: those pull requests get comments only.

I could paraphrase every section, so there is no comprehension Blocker.

## Findings

### The poll never sees the pull requests of GAOS's own fixes - Severity: Major
- Affected scope: §3 ("the poll alone does the work"), §4 (first paragraph), §2 ("The poll repairs"), §7 ("The labels of a row")
- Finding: The poll calls `reReview` only "for an open review row". `reviewRowLocked` (`dashboard/pullrequests.go:372-382`) writes no row for a pull request that is already a non-revision fix record. Those records go through `pollOne`, which the design does not change.
  - On a GAOS fix pull request, a re-review label therefore works only through the `pr.labeled` event. With an older Brain Town, or a missed event, nothing happens.
  - "Wait: the next poll asks again" is also false there, although the §6 footer still tells the developer to add the label.
  - §7 gives fix rows only the opening labels, so `ai-initial-review` and the re-review labels never show or filter on them.
- Recommendation: Either extend `pollOne` and the fix record to read labels and call `reReview`, or list fix pull requests as a non-goal and leave the label sentence out of their footer.

### "At most three AI reviews" is not what the plan delivers - Severity: Major
- Affected scope: §1 decision 2; §4 ("Both count towards the same numbers", "The most is two more runs per pull request"); §6 (footer)
- Finding: The revision loop plans review `k+1` while `k < reviseCap` (`dashboard/prrevision.go:994-995`), and BR-69 allows a cap of 10. A loop pull request can therefore pass round 3. The design keeps `PlanReReview`'s behaviour and never says so. The footer would read "Review 3 of 3" and then a fourth review would arrive with no footer. A failed round can also be started again, so "two more runs" is not the most either.
- Recommendation: State whether three is a limit on label-requested rounds only or on all reviews. If it is only the former, say what the footer shows when the loop is on, and reword the cost sentence as "two more rounds; a failed one can be started again by a person".

### A review that is clean but does not clear the block says nothing - Severity: Major
- Affected scope: §6 (The footer, The clear mark, Clearing step 3)
- Finding: The clear mark needs the cached context, `Whole`, not `Moved`, and an unchanged head. A large diff, a restart before the post, or a push during the review removes it. The review can then report no serious problem while the old block stays. Step 3 says only "None: stop". Only a refusal by GitHub adds a reason and tells somebody. After round 3 there is no further label to ask with, so the developer is stuck without an explanation.
- Recommendation: Define this outcome: the text in the review, the card's reason, and who is told. State it separately for round 2, where another round is left, and round 3.

### The waiting state gives the wrong reason for most waits - Severity: Major
- Affected scope: §7 ("re-review waiting"), against §4 steps 2-3 and table rows 3-8
- Finding: The title is fixed: "Waits for a new commit, or for the review before it to finish". The design also waits or refuses for the AI switch being off, a held review, an open fix, no reviewer, the card cap, a fork, a stranger and a draft. In those cases a new commit changes nothing. The real reason is only logged, and nothing is said on GitHub, where the developer added the label.
- Recommendation: Show the reasons that can be computed from the row, the cards and the product. For the others, say "or see the log" or keep the last reason. State explicitly that nothing is written on GitHub when a request waits or is refused.

### A canceled re-review card has no defined outcome - Severity: Major
- Affected scope: §4 table rows 2 and 4, "A round that is planned is used up"; §7 (`chip`, `startRefusal`)
- Finding: Row 2 returns an existing card "whatever its status". The recovery text covers only "fails or is blocked". A canceled card is final (`reviewCanceled`, `dashboard/reviewoutcome.go:161`), so a canceled round 2 cannot restart, and round 3 waits forever because round 2 is never posted. The `chip` rules name not started, blocked and failed, but not canceled.
- Recommendation: Decide it. Either a canceled round ends re-reviews for that pull request, with a chip that says so, or round 3 may follow a canceled round 2.

### `ai-initial-review` says "was started" when the review is only planned - Severity: Major
- Affected scope: §2, label table and "What each label is put on"; §4 ("else on a click")
- Finding: The label is added right after the card is planned, before its context is read. A product outside `GAOS_API_AUTORUN_PRODUCTS` starts only on a click, so the review may never run. The text on GitHub and in the legend, "The first AI review was started", would be false there. The repair rule spreads this to every non-canceled first card.
- Recommendation: Say "The first AI review was planned", or add the label when the card starts.

### Several project terms are used without a definition or link - Severity: Nit
- Affected scope: Terms; §2, §4, §5, §6
- Finding: These are neither defined nor linked: "review at merge", "repository card", "Merge OK", "issue token", "policy gap" and "lost" finding, "egress pass", "stranger", "Review now", "held", and card "finished". "Finished" decides table row 4 and means done, failed or canceled in the code.
- Recommendation: Add one line each to Terms, or link the design or BRD rule that defines it.

### "Round" has two meanings - Severity: Nit
- Affected scope: Terms ("Round"); §4 table row 6 and the bullet on the revision loop
- Finding: "Round" is defined as a review number, but row 6 says "a revision round". Revision round `k` leads to review round `k+1`, so the numbers differ by one.
- Recommendation: Use "revision" or "fix commit" for the loop's step.

### Table row 4 hides row 5 for unposted held cards - Severity: Nit
- Affected scope: §4 table rows 4 and 5
- Finding: Checks run in order. A card held for a secret or an injection is in Review and not posted, so row 4 answers `review-unfinished` first. An unfinished `pr-review:manual` card does the same. Row 5's `held` is reached only for cards that pass row 4, such as a posted review with a lost gap. A test of "every row" would not match the table's wording.
- Recommendation: Put row 5 before row 4.

### The event contract cannot be checked - Severity: Nit
- Affected scope: §3, `pr.labeled`
- Finding: The design says Brain Town makes this event, with `data.pr`, `data.label` and `data.draft`. Outside `.claude/`, which I did not search, `pr.labeled` appears in this repository only in the design. There is no version, link or anchor.
- Recommendation: Name the Brain Town version or contract page, or label it as an assumption.

### The filter's label count does not match what it offers - Severity: Nit
- Affected scope: §7, "The address"
- Finding: "All 26 labels" is the six plus all 20 of `labels.go`. The next paragraph leaves out the five severity labels, so the filter offers at most 21.
- Recommendation: Say 21, or say that 26 is a deliberate upper bound.

### Row 3 of the "put on" table mixes its columns - Severity: Nit
- Affected scope: §2, the last row for `ai-assisted` on an issue
- Finding: The "When" cell names a token instead of a time. The label's text, "An AI wrote this change", also reads oddly on an issue.
- Recommendation: Put the time in "When" and the token in "Where", and say why the issue gets the label.

### One line reference is off - Severity: Nit
- Affected scope: §5, `renderFindings` (`prrevision.go:565`)
- Finding: The function is at `dashboard/prrevision.go:557`. The other `prrevision.go`, `prreview.go`, `reviewoutcome.go`, `fixprpoll.go` and `githubwrite.go` anchors I checked are right.
- Recommendation: Correct it to 557.

### The delay before a label is noticed is not stated for the developer - Severity: Nit
- Affected scope: Terms ("Poll"); §3; §6 footer
- Finding: Without the event, a pull request older than 7 days is read hourly, and one older than 90 days is not read at all. A label there may seem ignored.
- Recommendation: State both limits in "How to ask for a re-review".

## Solid sections

§8, §9 and §11 are clear. The restart argument for clearing the block in §6 is easy to follow and agrees with `resumeReviews` and `landed`. The BRD rules this change contradicts (BR-61, BR-69, BR-74) are listed as amended in §12.

Not checked: `board_page_test.go:288`, the GitHub API limits, and the Brain Town side.

Counts: B=0 M=6 N=8
