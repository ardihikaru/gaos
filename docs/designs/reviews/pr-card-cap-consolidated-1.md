# pr-card-cap: round 1 (readiness and critic lenses, consolidated)

The target was rev 1. There were two zero-context reviewers, who were never sent into `.claude/`.
Counts: readiness B=1 M=8 N=1, critic B=3 M=4 N=5.

| Finding | Lens | Severity | Disposition | Note |
|---|---|---|---|---|
| "A merge is never refused" is false: a merge's unit-test and review-at-merge cards are capped | both | Blocker | PROPOSE FIX | §2.0: the cap now applies only to `pr.opened`; TC-545 and mergefinish test amended |
| D-117 is reserved by gitlab-forge | critic | Blocker | PROPOSE FIX | Renumbered to D-120 |
| Code written before approval | both | Blocker/Major | ESCALATE | The operator asked for the change end to end (2026-12-04); the draft code was rewritten to rev 2 |
| A capped row suppresses the D-116 review at merge | both | Major | PROPOSE FIX | `hasReviewRowLocked` ignores waiting rows |
| A new PR overtakes waiting ones | both | Major | PROPOSE FIX | No-overtaking rule (§2.2) |
| A waiting PR that merges or is reopened is lost | critic | Major | PROPOSE FIX | Merge: review at merge + visible row; reopen: row reset to open |
| replanCapped decisions left open | readiness | Major | PROPOSE FIX | Outcome table, event literal, order key |
| Sweep misses PRs with no row | both | Major/Nit | DECLINE (residual stated) | Live product cleaned by hand; one-off |
| resumeRevisions race and cost claim | both | Major | PROPOSE FIX | Claim per defect key, re-read before write, cost stated |
| No phases / wrong TC (544 → 545) / open range | readiness | Major | PROPOSE FIX | §5 phases; TC-545; TC-1025… |
| Anchors, `prepare` signature, note wording, "oldest" undefined | both | Nit | PROPOSE FIX | Fixed in rev 2 |
