# Analytics: triage of round 1 (2026-12-24)

Five reports on revision 1: comprehension, zoom-out, critic, readiness, security. No Blocker, no Critical, no High. The same finding from several reports is one row. Severities are the reviewers' own.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| A clean review's `(none)` items become violations (4 reports) | Major | PROPOSE FIX | §3: skipped when the item's severity is empty or `none`, as `sortReview` does |
| `findingCitation(item, nil)` can pick another code (3) | Major, SEC-3 Medium | PROPOSE FIX | §3: the known ids are an argument |
| The backfill counts findings that were never posted (5) | Major, SEC-3 Medium | PROPOSE FIX | §3: known ids are read from the card's own stored prompt, the rule of `reviewPoints` |
| The denominators and a pull request's date are not defined (4) | Major | PROPOSE FIX | §2: one cohort rule; the per-pull-request average is dropped |
| Repositories without a catalog look compliant | Major | PROPOSE FIX | §3 `Catalog`; §5 own wording |
| The backfill stalls and nobody sees it (2) | Major | PROPOSE FIX | §3: a pass every 10 minutes; the page shows how many are missing |
| A prune does not say that the row survives (2) | Major | PROPOSE FIX | §3: added to the certificate and the form |
| `schema_test.go` and the landing page are missing (2) | Major | PROPOSE FIX | §6 |
| A third cache for titles, source undecided (3) | Major / Nit | PROPOSE FIX | §5: `policyNumbers.index` |
| No phases | Major | PROPOSE FIX | §7 |
| Behaviours without a check | Major | PROPOSE FIX | §7 |
| SEC-1 the per-person table is open to every account | Medium | PROPOSE FIX | §4: auto-fix admins only |
| SEC-2 per-person records are kept for ever | Medium | PROPOSE FIX | §4: the login is removed after 24 months; no form to clear one login (DECLINE: no request for it yet) |
| SEC-4 two controls guard the view | Low | PROPOSE FIX | §4 names both; the test covers the three addresses |
| SEC-5 author reads that can never succeed (4) | Low / Nit | PROPOSE FIX | §3: final after a 404 or 410; stop on 401, 403, 429 |
| SEC-6 a branch name moves a developer out of the chart | Low | PROPOSE FIX | §4: only a stored GAOS record counts |
| `gaosOpened` adds nothing | Nit | CONTEST | the prefix test it would be replaced by is SEC-6 |
| Severity is stored and never shown (4) | Nit | PROPOSE FIX | removed |
| Heatmap steps do not add up | Nit | PROPOSE FIX | §5: fifths |
| Findings without a path merge; two spellings of a repository | Nit | PROPOSE FIX | §2 |
| BR-05 cited where BR-02 is the rule | Nit | PROPOSE FIX | §3 |
| The tooltip script duplicates the page | Nit | DECLINE | the operator asked for the best interaction; the script is small and gates nothing |
| Test ids, counts and record paths | Nit | PROPOSE FIX | §6, §7 |

The canary probe was not run in this round: the reviewers carry `omitClaudeMd` and were told not to open `.claude/`. That proves less than the probe does.

The operator asked on 2026-12-24, before the work began, that it go through to the merge without a further question. With no Blocker open, revision 2 is built on that basis.
