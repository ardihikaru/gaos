# board-initial-review, triage of round 1

Counts: comprehension B=0 M=6 N=6; critic B=0 M=7 N=3; readiness B=0 M=7 N=3; zoom-out B=0 M=4 N=3; security Critical=0 High=0 Medium=2 Low=3.
Isolation: a marker was planted in seven standing files; no report holds one, and the positive control did report it.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The admin trim misses the table and the send-back answer (all five; SEC-1) | Major, Medium | PROPOSE FIX | The field is set only by the handler, for an admin (§3.1). Nothing has to be trimmed |
| A second copy of `reviewDesk.action` (zoom-out) | Major | PROPOSE FIX | The desk decides (§3.1) |
| Replay asserted, not specified (all five; SEC-3) | Major, Low | PROPOSE FIX | The desk knows the replay |
| The button may start a re-review (four; SEC-2) | Major, Medium | PROPOSE FIX | Condition 5 |
| GitLab never gets the label (four) | Major | PROPOSE FIX | Condition 2 |
| The label is written before the review can start (three; SEC-4) | Major, Low | PROPOSE FIX | Written after the start, and logged (§3.3) |
| A labelled pull request with a failed review has no button (critic, comprehension) | Major | PROPOSE FIX | Stated in §2, with the way to retry |
| BR-56 and two guide pages (critic, readiness) | Major | PROPOSE FIX | §5 |
| No phases or commands (readiness) | Major | PROPOSE FIX | §4 |
| The tooltip does not name the override of the switch or the size (SEC-5) | Low | DECLINE | The card shows the size label, and Review now on the Pull requests page has the same wording |
| Two names for one action (zoom-out) | Nit | PROPOSE FIX | The button is called Review now |
| Refresh reference, click propagation, callers, placement, ten seconds, risks, terms | Nit | PROPOSE FIX | §2, §3.2, §3.3, §6 |
| Function-level detail (zoom-out) | Nit | DECLINE | The readiness rule asks for it |
