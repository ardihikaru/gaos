# notifications-hard-delete, triage of round 1

Counts: comprehension B=1 M=4 N=4; critic B=1 M=4 N=5; readiness B=1 M=6 N=2; zoom-out B=1 M=3 N=3; security Critical=0 High=2 Medium=3 Low=2.
Isolation: a marker was planted in seven standing files; no report holds one.
No second round was run: the Blockers are closed in the design, and TC-1524 asserts the fix of the first.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Notices are the only record of AI switch, AI profile and policy proposal changes (four; SEC-1) | Blocker, High | PROPOSE FIX | §3: they leave the page and stay stored |
| Numbers and version taken (all) | Blocker, Major, Low | PROPOSE FIX | D-175, TC-1524, TC-1525, v0.132.0 |
| The highest seq goes back after a second clear (four) | Major | PROPOSE FIX | §4: a running maximum over every clear |
| Log lines make replay depend on snapshots (four; SEC-5) | Major, Medium | PROPOSE FIX | §3: such a notice stays stored |
| "Deleted" shown before it is true (four; SEC-3) | Major, Medium | PROPOSE FIX | §4: refused while a write waits; an error when its own write fails |
| Any writing account can delete for good (SEC-2) | High | ACCEPTED RISK | The right is D-173's; put to the operator in the report |
| First boot deletes without a backup or a record (SEC-4) | Medium | PROPOSE FIX | A logged count and range; §4 |
| Phase order, boot shape, file list (readiness) | Major | PROPOSE FIX | §4 names them; one commit |
| The real delete can go unverified (readiness) | Major | PROPOSE FIX | §5: TC-125 must run |
| Daily cap reset (critic; SEC-6) | Nit, Low | ACCEPTED RISK | §4 |
| BR-04 lost a sentence, wording, stale pages, replay to a deleted seq (several) | Nit | PROPOSE FIX | §2 to §4 |
