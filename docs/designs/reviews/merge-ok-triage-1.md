# Triage, round 1: merge-ok

Reports: `merge-ok-{security,critic,readiness,zoom-out,comprehension}-review-1.md`, on revision 1. Section numbers are revision 2's. Findings that several lenses made are one row.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| #252 never gets the label, so never Merge OK (comprehension, readiness) | Blocker | PROPOSE FIX | Review now starts at `label` (§3.6) |
| The step machine rewrites every failure to `reviewer` (all lenses) | Blocker | PROPOSE FIX | the table and the named functions of §3.6 |
| Review again is refused after a high finding (four lenses) | Blocker | PROPOSE FIX | removed: §3.3, §8 |
| `none` above a real finding, and a list of checks (critic) | Blocker | PROPOSE FIX | the first verdict of §3.3 |
| The marker can be forged; GAOS polls its own verdict (SEC-1, critic, readiness, zoom-out) | High | PROPOSE FIX | the verdict is stored in GAOS; `stripMarkers` repeats. The AI's sentences stay in its own text: they decide nothing |
| The merge accepts commits GAOS never made and skips `mayPublish` (SEC-2, critic, comprehension) | High | PROPOSE FIX | §3.4 no. 3, §3.5 no. 1, file list in §2 |
| Merge under the relaxed guard (SEC-3) | Medium | PROPOSE FIX | §3.6 |
| A request for changes can be missed (SEC-4, readiness) | Medium | PROPOSE FIX | §3.4 no. 6 |
| The diff is not bound to its commit (SEC-5) | Medium | PROPOSE FIX | `moved` |
| Shortened patches, modes (SEC-6) | Medium | PROPOSE FIX | line counts; modes are GAOS's own commit's, checked by D-155 |
| Who merged can be lost (SEC-7) | Low | PROPOSE FIX | §3.4, §3.5 |
| Rules missed: BR-56, BR-62, `brd.html:1486`; the reversal is not stated (SEC-8, three lenses) | Major | PROPOSE FIX | §4 |
| A review that did not start counts as success (critic, readiness, zoom-out) | Major | PROPOSE FIX | §3.2 |
| Letter case gives two reviews (critic) | Major | PROPOSE FIX | `canonicalRow` |
| The card moves during a merge (critic) | Major | PROPOSE FIX | moves refused; the merge is always recorded |
| The watch uses up the quota; finished records (three lenses) | Major | PROPOSE FIX | §3.4 |
| Reordering breaks the replay; drop into Review (four lenses) | Major | PROPOSE FIX | both refused |
| "Closes the issue" is not always true (four lenses) | Major | PROPOSE FIX | §2 |
| The merge method may differ from the shown one (readiness, critic, zoom-out) | Major | PROPOSE FIX | only a merge commit |
| The table misses states; no reason for "not whole" (comprehension, readiness) | Major | PROPOSE FIX | rows 4 to 10, verdict sentences |
| Time budgets (comprehension, readiness) | Major | PROPOSE FIX | §3.6 |
| No phases (readiness) | Major | PROPOSE FIX | §5 |
| Review again re-rolls the verdict (zoom-out) | Major | PROPOSE FIX | removed |
| `addLabels` exists; wrong lines; the packet clause (three lenses) | Nit | PROPOSE FIX | |
