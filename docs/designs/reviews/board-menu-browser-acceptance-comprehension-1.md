# Review round 1: board-menu-browser-acceptance.md, lens comprehension (revision 1)

Reviewer: gaos-goldfish-comprehension, zero context. Counts reported: B=1 M=4 N=9.

Findings, as the reviewer titled them (path and line only, no secret text). The full text was returned to the author in the session; this record keeps title, severity and the author's disposition.

## Triage (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Second colour scheme does not change the theme: a gaos_theme cookie wins over emulateMedia | Blocker | PROPOSE FIX | Verified at page.html:36-39 and app.js:25,808. 2.3 now sets the cookie, navigates, and T0 checks data-theme; C1 compares the two backgrounds |
| Local dashboard has no /app prefix, every path assumes it | Major | PROPOSE FIX | GAOS_ACCEPT_URL is now the base including the edge prefix (2.2) |
| GAOS_ACCEPT_PRODUCT may be a slug but the board route takes the id | Major | PROPOSE FIX | Id read from #board-host[data-product] (2.3) |
| check-stacks PATH rules contradict; assertion 3 can reach npm | Major | PROPOSE FIX | 2.5: exact PATH dir, stubs for node/npm/curl with markers |
| N10 chip double-click opens a sheet | Major | PROPOSE FIX | Bare dblclick event on a named chip class; no real clicks |
| Fresh document may not match the page (headers) | Nit | PROPOSE FIX | Same headers sent (2.3) |
| Mode 600/400 vs no group/other bit | Nit | PROPOSE FIX | mode & 077 == 0 |
| Self-test: commit, URL match, expected failures | Nit | PROPOSE FIX | v0.99.0, path match, P2 and N13 (2.4) |
| How the cookie reaches the context | Nit | PROPOSE FIX | context.request.post, gaos_bo cookie required |
| Register negative row omits N13 | Nit | PROPOSE FIX | N1-N13 |
| Right-click E1 only checked on a Done card | Nit | PROPOSE FIX | Split into P10a (unconditional) and P10b |
| live-aim-run.sh line anchors wrong | Nit | PROPOSE FIX | 39-41, 45-54, 58-65 |
| The scheduler's sentence has no anchor | Nit | PROPOSE FIX | board.go:240 cited |
| Claims anchored in .claude/ cannot be checked by the reviewer | Nit | PROPOSE FIX | Section 1 quotes the rule and D-025 inline; frontend.md:40 quoted in 2.2 |
