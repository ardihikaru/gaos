# Review round 1: board-menu-browser-acceptance.md, lens zoom-out (revision 1)

Reviewer: gaos-goldfish-zoom-out, zero context. Counts reported: B=0 M=4 N=5.

Findings, as the reviewer titled them (path and line only, no secret text). The full text was returned to the author in the session; this record keeps title, severity and the author's disposition.

## Triage (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| /app prefix hard-coded, local mode cannot work | Major | PROPOSE FIX | See comprehension; base URL includes the prefix |
| Floor of 25 checks is a weak stand-in for an exact count | Major | PROPOSE FIX | Replaced by an always-run list and a may-skip list with printed skips (2.3) |
| Dry-run assertion cannot catch the regression it targets (set -u, no -e) | Major | PROPOSE FIX | Stub node/npm/curl with markers; gate before mktemp |
| N10 chip undecided, double-click changes the page | Major | PROPOSE FIX | Bare dblclick event |
| N13 repeats the abort rule; register row omits it | Nit | PROPOSE FIX | N13 is the one place; row says N1-N13 |
| live-aim-run.sh citations wrong | Nit | PROPOSE FIX | Corrected |
| Self-test route must ignore the query string | Nit | PROPOSE FIX | Path match (2.4) |
| Expected self-test failures not pinned down | Nit | PROPOSE FIX | P2 and N13 asserted, nothing else |
| Email and product regexes protect nothing | Nit | PROPOSE FIX | Email reduced to non-empty/no whitespace; product regex kept because it builds a URL path |
