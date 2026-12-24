PROBE: NO

# Comprehension review: `docs/designs/pr-size-labels.md`, revision 1

## What this proposes

1. **Measure.** For each opened pull request, GAOS reads the file list, leaves out vendored files, lockfiles, generated files and pure renames, and always counts migrations. The result is normal, big (over 400 lines or 15 files) or huge (over 1,000 lines or 30 files). The larger of the two sizes wins.
2. **Store.** The class, line count, file count, the commit and base measured (`SizeOf`), and a note (`""`, `skipped` or `exempt`) go on the pull request row. No event is emitted.
3. **Plan.** A huge pull request is treated like one in a repository whose AI review is off. It gets no reviewer card at open or at merge, but keeps its QA card and row. An admin's explicit request still runs and marks it `exempt`.
4. **Follow.** The existing poll measures again when the head or base changes, corrects the labels, and plans a skipped review once the pull request is no longer huge. Re-review labels and the revision loop wait while it is huge and not exempt.
5. **Label.** Two new GitHub labels are added. GAOS may now remove those two, which amends BR-83. GitLab is measured but not labelled.
6. **Show.** A review chip, a drawer line, filter entries and legend entries.

## How the existing system works, per this document

- Every opened pull request in a linked repository gets a reviewer card and a QA card, whatever its size.
- D-165 already lets a repository have its AI review off. The planner decides, and `Asked` marks a person's request.
- A per-product card cap makes opened pull requests wait, and `replanCapped` plans them later.
- A poller reads open rows every 5 minutes for 7 days, then hourly.
- Labels ask for reviews 2 and 3. GAOS adds labels but never removes one.
- The revision loop pushes fixes to agents' pull requests and then plans another review.

I checked these against the code, and they hold except where a finding says otherwise. One sentence in §3.5 could not be paraphrased (last finding).

## Findings

### The exemption cannot be reached for a pull request that already has a review card - Severity: Major
- Affected scope: §2 (rows "becomes huge", "`#1-re-review`", "Review now"), §3.3 (`SizeNote`), §7 second bullet
- Finding:
  - `exempt` is set only by the planner, on an opened event with `ev.Asked`. `reviewNow` reaches the planner only when no reviewer card exists. Otherwise it returns through `restartReview` (`dashboard/reviewnow.go:489-492`).
  - `startRefusal` also refuses a pull request whose latest review is posted (`dashboard/reviewoutcome.go:193-196`).
  - So a normal pull request that is reviewed and then grows to huge can never be exempted. Its re-review label waits forever with "split it".
  - Review now on a huge one with a failed or blocked card does run, but leaves the note empty, so later re-review labels still wait.
  - The words "a reviewer card is planned or exists" and "Review now is the way out" suggest the opposite.
- Recommendation: Say how an admin exempts a huge pull request that already has a card, and which store write sets the note. Otherwise state in §2 and §7 that no exemption exists there. Add a test for the grown-after-review case.

### The largest GitLab merge requests are reviewed as unmeasured - Severity: Major
- Affected scope: §2 (GitLab paragraph), §3.1 (short listing), §3.3 (failure rule)
- Finding:
  - The GitLab `pullFiles` returns `errTooManyFiles` above 300 files (`dashboard/gitlab.go:653-654`). It is a non-transient refusal (`gitlab.go:54`, `prflow.go:606-610`).
  - Under §3.3 the size then stays unmeasured and "the review goes on as today". The clearest huge case is therefore the one not skipped, although §2 says size is "measured, shown and obeyed" on GitLab.
  - The short-listing rule cannot help, because no list is returned.
  - GitLab line counts come from the diff text (`gitlab.go:650`), so a diff GitLab leaves empty counts as no lines. The document does not mention this.
- Recommendation: State that `errTooManyFiles` means huge, and what `Lines`, `Files` and the drawer show then. State the GitLab line-count limit in §7. Add a test.

### A size label a person removed does not come back when the size returns - Severity: Major
- Affected scope: §2 ("A person removes the size label"), §3.5 (`aiLabeler.size`)
- Finding:
  - §2 promises that GAOS does not put the label back "until the size changes".
  - §3.5 drops a name from `LabelsSeen` only for a size label that is in `have`. A label the person removed is not in `have`, so it stays in `LabelsSeen`.
  - Example: big, the person removes `big-pull-request`, it grows to huge, then shrinks to big. GAOS never adds the big label again.
- Recommendation: On a class change, clear from `LabelsSeen` every size label except the wanted one, whether or not it is in `have`. Extend test 5 with this sequence.

### The revision loop's log will not say why, and the wait is not like a full cap - Severity: Major
- Affected scope: §2 (revision loop row), §3.4 last paragraph
- Finding:
  - The document says the caller logs `Skipped: "huge-pull-request"`. `ArcadeStore.PlanReReview` discards the result and returns an empty `Result{}` (`dashboard/prrevision.go:488-497`), so on the ArcadeDB store the reason is blank.
  - "Tries again later, as it does for a full cap" also hides a difference. A cap clears by itself; a huge pull request may not.
  - `ReviseDone` stays false, so `resumeRevisions` runs `finishRevision` every 5 minutes (`main.go:759-768`). Each run reads the forge's comments and logs a line, until the pull request shrinks or closes.
- Recommendation: Make the ArcadeStore wrapper pass `Skipped` through, and name that change. Decide whether the retry for a huge pull request is accepted, and record its cost in §7, or bound it.

### Only BR-83 is listed as amended, but other rules change - Severity: Major
- Affected scope: header, §3.5, §4 (registers)
- Finding: The design changes behaviour stated in at least three other rules:
  - BR-72: a request that is QA at open and not at merge "gets … a review at merge".
  - BR-74: a refused pull request waits. Here, Review now on a huge one is refused while the cap is full.
  - BR-69: the loop pushes "and then reviews again".

  D-165, the model for this change, amended BR-61, BR-72 and BR-74 for the same effects (`decision-log.html`, D-165). If only BR-84 and BR-83 change, the BRD will contradict itself.
- Recommendation: List each amended rule with its new wording, including BR-61 and BR-69, or say why BR-84 alone is enough.

### An exemption has no defined end - Severity: Major
- Affected scope: §2 (exemption row), §3.2 (`SetPRSize`), §3.3 (`SizeNote`)
- Finding: §3.3 clears the note when "not huge", but only on an opened event. The poll uses `SetPRSize`, which writes the four size fields "and nothing else". An exempt pull request that shrinks to normal and later grows to huge is still exempt. The document does not say whether that is intended.
- Recommendation: State the lifetime: for the whole pull request, or until it stops being huge. If the second, say which write clears the note.

### The file list misses a test that will fail - Severity: Nit
- Affected scope: §4
- Finding: `dashboard/labelfilter_test.go:145-150` requires exactly 21 offered labels. Two new entries in `aiLabels` make it 23. The file is not in §4, and the design contract requires a complete change list.
- Recommendation: Add `labelfilter_test.go`.

### Project terms are used without a definition or link - Severity: Nit
- Affected scope: §2, §3.2 to §3.4
- Finding: These are neither defined nor linked: Brain Town, auto-fix admin, the row, the card cap and "waiting mark", `ev.Asked`, `ev.QA == QANo`, `ev.NoReview`, the revision loop, and "the D-165 rules". Several carry the core logic; "exactly the D-165 rules" needs another document to understand.
- Recommendation: Add a short glossary, or link `docs/designs/repo-review-switch.md`, `pr-card-cap.md` and `re-review-labels.md` at first use.

### One sentence about the legend cannot be understood - Severity: Nit
- Affected scope: §3.5, paragraph after the label table
- Finding: "The legend says 'The labels that mark AI work'-style texts nowhere for this group" has no clear meaning. An implementer cannot tell whether legend text must change. I found no such text in the legend code; the phrase appears in comments in `ailabels.go:16` and `setup-ai-labels.sh:2`.
- Recommendation: Say plainly what changes, for example: "The legend shows the two texts above; no other legend text changes."

§1, the limits and counting order in §3.1, and §6 are clear. The anchors I checked there are correct.

Counts: B=0 M=6 N=3
