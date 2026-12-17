# Review round 1: board-menu-browser-acceptance.md, lens readiness (revision 1)

Reviewer: gaos-goldfish-readiness, zero context. Counts reported: B=0 M=10 N=5.

Findings, as the reviewer titled them (path and line only, no secret text). The full text was returned to the author in the session; this record keeps title, severity and the author's disposition.

## Triage (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Module resolution relies on NODE_PATH | Major | PROPOSE FIX | createRequire |
| Local URL allowed but paths assume /app | Major | PROPOSE FIX | Base URL |
| Product slug vs id for the board route | Major | PROPOSE FIX | Id from the page |
| PATH rules contradict; npm reachable in the deploy pre-flight | Major | PROPOSE FIX | 2.5 exact PATH and stubs |
| The three check-stacks ok/failure lines not stated | Major | PROPOSE FIX | Exact strings in 2.5 (now four assertions) |
| Self-test cannot be reproduced | Major | PROPOSE FIX | Tag, extraction command, route match, expected failures |
| P14 at most 12 ambiguous | Major | PROPOSE FIX | One card per status, first in DOM order, at most 12 statuses |
| Conditional checks leave sample and expected values undecided | Major | PROPOSE FIX | Sample defined, hard FAIL when none; P11 source named; P12 conditional |
| Chip double-click opens a sheet; order and cleanup unspecified | Major | PROPOSE FIX | Order and reset specified; bare dblclick |
| No cadence row; register lede goes stale | Major | PROPOSE FIX | Cadence row and lede wording in 2.1 |
| Mode rule; line anchors; N13 row; exit codes; P7 alpha | Nit | PROPOSE FIX | All corrected |
