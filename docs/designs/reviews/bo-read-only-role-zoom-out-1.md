# Review round 1: bo-read-only-role.md, lens zoom-out (revision 1)

Reviewer: gaos-goldfish-zoom-out, zero context. Counts reported: B=1 M=2 N=3.

Findings as the reviewer titled them (path and line only). The full text went to the author in the session; this record keeps title, severity and the author's disposition.

## Triage (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The design answers OQ-37 and goes against D-028 without recording a decision | Blocker | PROPOSE FIX | D-141 is added; D-028 and OQ-37 cited; the auditor motivation is dropped; BRD, decision log and OQ-37 added to the change list |
| Test 4 rebuilds an existing guard (TestEveryRouteIsClassified, readOnlyGET), and 42 is wrong | Major | PROPOSE FIX | Test 4 dropped; the existing guard is the control |
| Method = write is false for POST /ui/notices/seen | Major | PROPOSE FIX | A named exemption, kept to that one route, with its own test |
| New tests use stub routes when the real route table exists | Nit | PROPOSE FIX | Test 2 loops over the real patterns |
| Runbook detail and unrelated work in the design | Nit | PROPOSE FIX | The runbook moves to the sign-in guide; the notification becomes an operator action |
| README.md listed twice | Nit | PROPOSE FIX | Merged |
