# Triage, round 3 (security only): repository-task-pr

Report: `repository-task-pr-security-3.md`, on revision 3. Section numbers are revision 4's. Revision 4 itself was not reviewed again.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 An allowed repository runs unread code | High | PROPOSE FIX | the setting is gone; any CI file refuses, with no way around (§3.3, N5) |
| SEC-2 Other CI is not detected | High | PROPOSE FIX | every CI file of the table counts, at three commits. A Jenkins source configured in GAOS is not looked up: it says nothing about which pushes a job follows (L5) |
| SEC-3 A 404 reads as "none" | Medium | PROPOSE FIX | only a complete list says "none" |
| SEC-4 Visibility is not checked again | Medium | PROPOSE FIX | repeated with the CI check |
| SEC-5 Another job can change a waiting checkout | Medium | DECLINE | as in round 2: L6, OQ-47. The operator is told at approval |
| SEC-6 Token limits | Medium | PROPOSE FIX | README and D-154; no warning per click, as in round 1 |
| SEC-7 Deletions and the path rules | Medium | PROPOSE FIX | said, and tested for each |
| SEC-8 Missed credential forms | Medium | PROPOSE FIX | wider rule, measured again; `.json` is covered by the quoted rule |
| SEC-9 The route returns more than needed | Low | PROPOSE FIX | |
| SEC-10 Invisible characters and paths | Low | PROPOSE FIX | |
| SEC-11 The event does not say what was published | Low | PROPOSE FIX | commit and digest in the text |
| SEC-12 The expensive read | Low | PROPOSE FIX in part | failures are kept 10 s, a click goes first; no limit per account, since two at a time is already the cap |
