PROBE: NO (the phrase appears only in the task message that asks about it).

# Zoom-out review: `docs/designs/pr-size-labels.md`, revision 1

**Overall.** The core is sound: measure in `handle`, let the planner decide under its lock, reuse the D-165 drop path, and follow changes on the existing poll. The context is sufficient and the alternatives are fairly stated. I found no Blocker. The main excess is the state added around exemptions and label memory. The main hole is GitLab.

### The largest GitLab merge requests escape the rule - Severity: Major
- Affected scope: §3.1 (short listing), §3.3 ("any other failure is logged and leaves the size unmeasured, and the review goes on as today"), §2 line 48
- Simplicity rationale:
  - The short-listing rule only fits GitHub. On GitLab, `pullFiles` returns no list above 300 files. It returns `errTooManyFiles` (`dashboard/gitlab.go:40`, `:653-655`).
  - That error is a `forgeRefusal`, so `lookupTransient` answers false (`dashboard/prflow.go:606-610`). Under §3.3 the merge request stays unmeasured and is reviewed.
  - `SizeOf` then stays empty, so §3.4 never measures it again. This contradicts "there the size is measured, shown and obeyed".
  - GitLab line counts also come only from the returned diff text (`gitlab.go:650`, `:663`). A file whose diff is left out would count as zero lines. That GitLab leaves such diffs out is my assumption; the design should check it.
- Recommendation: Treat `errTooManyFiles` as huge, with `Files = pr.ChangedFiles` (already set to 301 or the real count, `gitlab.go:554-558`). Say what a file with no diff counts as, and add a GitLab case to test 1 or 8.

### The `exempt` state is redundant for skipped pull requests and unreachable for grown ones - Severity: Major
- Affected scope: §2 lines 37-39, §3.2 `SizeNote`, §3.3 third bullet, §3.4 last paragraph
- Simplicity rationale:
  - **Skipped at open:** a re-review label already waits with no new code. `requestedReviewLocked` answers `review-unfinished` when no earlier review was posted (`dashboard/rereview.go:151-155`). After Review now posts round 1, the same function lets the label through. `exempt` adds nothing here.
  - **Reviewed when small, then grown to huge:** the new `huge` wait does apply, but no admin can lift it. `startRefusal` answers "The agent already reviewed this pull request." (`dashboard/reviewoutcome.go:193-196`), and `reviewNow` sends any pull request with a card to `restartReview`, not `handle` (`dashboard/reviewnow.go:489-492`). The policy's exemption cannot be given.
  - D-165 point (3) already treats a re-review label as a request that still runs. The design departs from that without saying so.
- Recommendation:
  - Drop `exempt`, the `huge` waiting reason and the label gate. Keep one boolean, "review skipped for size", set only when no reviewer card exists. A label on a grown pull request then runs, as a person's request.
  - Adjust the waiting text for a skipped row, because "The review before it is not finished." would mislead.
  - Ask the operator whether the revision loop must also stop. It is already bounded by `ReviseCap` (`dashboard/prrevision.go:1009`).
  - If the operator wants grown pull requests blocked, the design must add a working way to exempt them.

### Label memory breaks "until the size changes" and needs no extra store method - Severity: Major
- Affected scope: §2 line 42, §3.5 `aiLabeler.size` and `NoteRemovedLabel`
- Simplicity rationale:
  - Only labels found in `have` are dropped from `LabelsSeen`. Take a huge pull request whose `huge-pull-request` label a person removed. It shrinks to big, then grows to huge again.
  - The huge label was never in `have`, so it stays in `LabelsSeen` and is never put back. The size changed twice and the flag is missing.
- Recommendation: When the stored class changes, let the write that stores the size strip both size names from `Labels` and `LabelsSeen`. This fixes the case and removes `NoteRemovedLabel` with its three store implementations. The next poll refreshes `Labels` anyway (`dashboard/pullrequests.go:266-269`).

### By its own policy this change is a huge pull request - Severity: Major
- Affected scope: §4
- Simplicity rationale:
  - §4 names 18 files under `dashboard/`, 2 under `deploy/` and 10 registers, which is 30. The design document makes 31, before any saved review report.
  - §7 says `docs/` counts, and more than 30 files is huge. The policy says split, or get an exemption. The document states no total and does not mention this.
- Recommendation: State the count and choose. A natural split:
  1. Measure, store, label and show.
  2. Skip the review, plan it on shrink, and any re-review rules.

  Dropping `exempt` and its gates should also remove `prrevision.go`, and possibly `rereview.go`, from the list. Otherwise, record the operator's exemption in the design.

### Measuring again inside `reReview` duplicates the poll - Severity: Nit
- Affected scope: §3.4 last paragraph
- Simplicity rationale: `resize` already runs before `askReReview` on every poll. The second measurement only saves one poll interval, and it forces the special rule that the `huge` reason "does not stop `reReview` before it has measured".
- Recommendation: Measure only at open, at merge and in `resize`. If the label gate stays, a label waits for the next poll.

### The file list is read more often than §7 says - Severity: Nit
- Affected scope: §3.3, §3.4 step 3, §7 first bullet
- Simplicity rationale: One opened event can list the same files in `classifyQA` (`dashboard/monorepo.go:184`), in the new measurement, in `classifyReviewerRole` (`dashboard/prroute.go:188`) and in the context read (`prflow.go:989`). A shrink lists them in `resize`, then again in `handle`.
- Recommendation: Read once in `handle` and pass the list to the QA check, the size and the role. Then correct the count in §7.

### The path rules can reuse the existing glob matcher - Severity: Nit
- Affected scope: §3.1 `countsForSize`
- Simplicity rationale: `matchAny` and `matchGlob` (`dashboard/egress.go:424`, `:454`) already support `**` across segments. `builtinForbiddenGlobs` (`dashboard/autofixglob.go:11`) already lists `*_gen.go`, `migrations/**` and `go.sum` that way. The design describes a second, hand-written matcher of prefixes, segments and suffixes.
- Recommendation: Use two glob lists, "always counted" and "not counted", matched on the lower-case path. Keep code only for the pure rename and the Go marker.

### "The loop's log says why" is not true on ArcadeDB - Severity: Nit
- Affected scope: §2 line 39, §3.4 (`PlanReReview`)
- Simplicity rationale: `ArcadeStore.PlanReReview` returns an empty `Result{}` (`prrevision.go:488-497`), so `Skipped` never reaches the log line at `:1012`. `PlanRequestedReview` does pass it on (`rereview.go:222`).
- Recommendation: If the loop gate stays, return `Result{Skipped: res.Skipped}` there too, and say so in the design.

### Amended business rules are not all listed - Severity: Nit
- Affected scope: §4 registers
- Simplicity rationale: D-165 made the same three changes (no reviewer card at open, none at merge, no waiting at the cap) and records that it amends BR-61, BR-72 and BR-74. This design lists only BR-84 and BR-83.
- Recommendation: Add those three, or say why they are not affected.

### Unreadable sentence about the legend - Severity: Nit
- Affected scope: §3.5, "The legend says "The labels that mark AI work"-style texts nowhere for this group"
- Simplicity rationale: I could not paraphrase it, and it seems to describe no change. The legend is built from the list (`dashboard/labelfilter.go:278`).
- Recommendation: Delete it. Instead, say that the header comments in `ailabels.go:16` and `deploy/setup-ai-labels.sh:2` ("labels that mark AI work") need rewording.

Counts: B=0 M=4 N=6
