# Triage of round 1: iso-local-times

Reports: `iso-local-times-review-1.md` (comprehension), `-review-2.md` (critic), `-review-3.md` (readiness), `-review-4.md` (zoom-out), `-security-review-1.md`. 0 Blockers, 10 Majors, 24 Minors; many name the same defect. Isolation: no marker in a report; the control saw the project rules, the reviewer did not.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| File list and count wrong (all five) | Major / Minor | PROPOSE FIX | `absTime`, `afClock` and `confirmTime` stay as wrappers, so their callers do not change; the 15 files are named |
| Finished time can come from a failed attempt (4, 2) | Major / Minor | PROPOSE FIX | `AIProgress`, only `aiAnswered` |
| `CardTiming` is costly and read when not shown (4, 2, security) | Major / Minor | PROPOSE FIX | `AIProgress`; no read while busy |
| "Took" includes ai-manager's queue (3) | Major | PROPOSE FIX | the sentence says "from sending to answer" |
| Existing QA rows and documents go stale (3, 2) | Major / Minor | PROPOSE FIX | named in §4 |
| Scope contradicts itself on two pages (2, 4) | Major | PROPOSE FIX | §2 and §7 |
| The public timeline JSON changes (security) | Major | PROPOSE FIX | the exception of §3.2, with its documentation |
| Two cap messages only reach logs (all five) | Major / Minor | PROPOSE FIX | the rows are dropped |
| The line is missing after the merge and in other states (1) | Minor | PROPOSE FIX | shown for open and merged; the rest is listed |
| A running re-review is not shown (2) | Minor | PROPOSE FIX | §2 |
| Wrong claim about GitHub being down (2) | Minor | PROPOSE FIX | §3.3 |
| "Four forms" undercounts (1) | Minor | PROPOSE FIX | "several" |
| TC-1433 is not decidable and has gaps (1, 2, 3, 4) | Minor | PROPOSE FIX | patterns, by function, templates too |
| Reset wording, field and clock open (3) | Minor | PROPOSE FIX | §2, §3.1, §3.2 |
| Fallback has no test (3) | Minor | PROPOSE FIX | TC-1429 |
| No phases or commands (3) | Minor | PROPOSE FIX | §4 |
| Deployment guide omitted (3) | Minor | PROPOSE FIX | `deploy/README.md` |
| Zone data lacks a stated need (4) | Minor | PROPOSE FIX | §3.1 |
| Tests must expect an escaped `+` (security) | Minor | PROPOSE FIX | §5 |
