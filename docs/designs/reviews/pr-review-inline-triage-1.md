# Triage of round 1, `pr-review-inline.md`

Reports: `pr-review-inline-comprehension-1.md` (C), `-zoomout-1.md` (Z), `-critic-1.md` (K), `-readiness-1.md` (R), `-security-review-1.md` (S). Severities are the reviewers' own. "§" is revision 2.

Isolation: the positive control reported the canary; the reviewer probe did not.

| Finding | Severity | Disposition |
|---|---|---|
| K backtest cannot send, route round the AI switch; S SEC-2; R turn configuration | Blocker, High, Major | PROPOSE FIX: the subcommand opens no connection (§6) |
| S SEC-1, C, K, R: *Review again* closes a secret hold | High, Major | PROPOSE FIX: *Review again* removed (§10) |
| Z, K round numbers collide with the revision loop | Major | PROPOSE FIX: removed with *Review again* |
| C, K agent's pull request has no way forward | Major | PROPOSE FIX: removed with it; a failed review is `pr-review-filter.md` |
| C, R the GitLab premise is false | Major | PROPOSE FIX: removed with it |
| R drawer link; S SEC-6 no actor; K, C, R, S SEC-8 a full page of reviews; K blocked cards "under way"; R Arcade wrapper | Major, Medium, Low, Nit | PROPOSE FIX: removed with it |
| C, K, R a failed diff read still starts the review | Major | CONTEST: `dashboard/board.go:580` refuses to start a card whose context is not cached, on every path. The path that raised it is removed anyway |
| Z, K, C, R "GAOS reviews once" becomes false | Major, Nit | PROPOSE FIX: the line stays true, since no second round by hand is added |
| K, R, S SEC-7 letter case makes a second card | Major, Medium | PROPOSE FIX: canonical name from the forge (§5), TC-1295 |
| Z `parsePRLink` rebuilds parsers and drops GitLab; K GitLab unclear | Major, Nit | PROPOSE FIX: a wrapper on the two parsers (§5) |
| Z, C the revision loop loses findings at 4 KiB; K replies start a revision | Major | PROPOSE FIX: agents' pull requests keep one body (§4.3) |
| Z, C `Applies to` missing from some entries | Major | PROPOSE FIX: contract sentence (§3), counts per catalog (§2) |
| Z backtest ships with what it measures | Major | PROPOSE FIX: first commit, baseline from its build (§6) |
| C, R backtest scoring open | Major | PROPOSE FIX: §6 |
| S SEC-3, K, C pieces are not substrings of screened text | Medium, Nit | PROPOSE FIX: screened again (§4.3), TC-1293 |
| S SEC-4 `suggestion` fence | Medium | PROPOSE FIX: tag removed (§4.2) |
| S SEC-5 case files | Medium | PROPOSE FIX: checks in the binary (§6), TC-1286 |
| C inline threads can block merges | Major | PROPOSE FIX for the risk (§9); DECLINE the off switch: the previous tag is the rollback, and a setting nobody needs is one more to test |
| Z, K, R, C BRD, `agents.html` not in the change list | Major | PROPOSE FIX: §7 |
| R no phases; change list; controls' states; contract untested; anchor and hunk grammar | Major | PROPOSE FIX: §7, §5, §3, §4 |
| Z, K item splitters differ | Nit | PROPOSE FIX: `reviewItems` (§4.2) |
| C hunk header without a count; 47 against 48; what the sizes measure; "byte for byte"; terms and anchors; R suffix; Z counts; K GitHub claims without a source | Nit | PROPOSE FIX: §1, §2, §4 |
| Z low-level detail | Nit | DECLINE: readiness asked for the grammar |
