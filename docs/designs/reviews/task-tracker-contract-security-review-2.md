# Security review 2: `docs/designs/task-tracker-contract.md` (revision 2)

Reviewer: `gaos-goldfish-security`, zero context. The findings are condensed by the author; titles, severities and
remedies are the reviewer's own. Counts: Critical=0 High=0 Medium=3 Low=4.

| # | Finding | Severity |
|---|---|---|
| SEC-1 | Taking the code from the rows lets a PR author redirect the write-back and the QA notice after planning, and it gives `pr:` bundles write-backs | Medium |
| SEC-2 | The reference tracker adds the contract methods but never removes the private ones from GAOS's grant | Medium |
| SEC-3 | The deny-list is partial (`*.bt-*`, `*.traffic-*`), and a shell bypasses a `Read` rule | Medium |
| SEC-4 | The link refusal applies at load only, not on the credential reload or to the profile folder; `Lstat`+`ReadFile` leaves a time-of-check/time-of-use gap | Low |
| SEC-5 | The quoted BR-63 amendment drops its data-handling clauses | Low |
| SEC-6 | The name survives outside tracked files (posted comments, old URL), and profile names could carry it back in | Low |
| SEC-7 | The credential backups have no path, mode or end date | Low |

## Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 | Medium | PROPOSE FIX | §6.4: the code is read from the key (any key that does not start with `pr:`); the rows rule is dropped; TC-1015 |
| SEC-2 | Medium | PROPOSE FIX | §10 follow-up due 2026-12-11, recorded in D-118 and §19 |
| SEC-3 | Medium | PROPOSE FIX | §4.3 denies `deploy/stacks/prod.*` and `/**`; TC-1024. The shell path stays OQ-45 (ESCALATE) |
| SEC-4 | Low | PROPOSE FIX | §4.1 one `O_NOFOLLOW` reader for load and reload; a linked profile folder is refused; TC-1006, TC-1007 |
| SEC-5 | Low | PROPOSE FIX | §15 sentence-level diff; the other sentences are kept word for word |
| SEC-6 | Low | PROPOSE FIX | §4.1 neutral profile names; §9 residue list joins OQ-46 |
| SEC-7 | Low | PROPOSE FIX | §13 step 2 `prod.pr-legacy-backup/`, deleted at the follow-up |
