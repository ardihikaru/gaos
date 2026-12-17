# pr-reviewer-split: round 1 (five lenses), condensed record and triage

Reviewers: comprehension, zoom-out, critic, readiness, security. This file keeps each
finding's claim and the author's triage; it holds no secret text. The full reports were
returned in-session and are summarised here, not copied verbatim.

| # | Finding (lenses that raised it) | Severity | Triage | Where addressed |
|---|---|---|---|---|
| 1 | Changed files are fetched after cards are planned; `prCardsFor` is pure and runs under the store lock (all five) | Blocker | **Accept** | Rev 2 §3.2: pre-planning classification on the `classifyQA` pattern, class carried on `PREvent` |
| 2 | Reviewer cards are found by the job key `pr-reviewer` in ~10 places (cache, moot-cancel, `isReviewerJob`, PR row, merged review, re-review, API, QA) (all five) | Blocker | **Accept, avoid** | Rev 2 §3.1: the job key and the cache key stay `pr-reviewer`; only the card's **role** varies |
| 3 | Three reviews of one PR: three posts, alerts, defects, re-review keys undefined (all five) | Blocker | **Accept, avoid** | Rev 2 §3.1: exactly one reviewer card per PR; its role is the dominant class |
| 4 | Role regexps in `04-execution.sql`, `05-capacity.sql`, `17-defects.sql` refuse new roles (zoom-out, critic) | Blocker | **Accept** | Rev 2 §3.3: new schema file |
| 5 | Default ON contradicts BR-77 and flips every deployment with no saved row (all five) | Blocker/High | **Accept the effect, record it** | Rev 2 §2: BR-77 amended, D-134, changelog "On upgrade", actor `default` |
| 6 | Zero Deep Search hits turns the evidence gate off; the PR author controls title and paths (security) | High | **Accept** | Rev 2 §4.3: gate keyed on role and repo kind, never on hit count; query uses GAOS-controlled terms only |
| 7 | Reusing the catalog token widens the read scope; plain HTTP (security) | High/Low | **Accept** | Rev 2 §4.2: separate token, https required, source allowlist |
| 8 | Evidence contract is Go-specific; `PolicyDocsBase` taken from the response (comprehension, critic, security) | Major | **Accept** | Rev 2 §3.5, §4.3: per-role contract; docs base is the configured origin |
| 9 | Routing rules undefined, steerable, ts-backend and `_test.go` misrouted, clash with D-116 (all five) | Major | **Accept** | Rev 2 §3.2: total ordered rule table, repo kind first, D-116 respected |
| 10 | Card cap and spend (zoom-out, critic, readiness, security) | Major | **Resolved by #3** | One card per PR: cap arithmetic unchanged |
| 11 | Assignment truth table, vendor policy inheritance (critic, readiness) | Major | **Accept** | Rev 2 §3.4 |
| 12 | Private platform names and source paths in a tracked file, D-085 (all five) | Major | **Accept** | Rev 2 uses neutral names; sources are configuration |
| 13 | Change list lacks the docs, BRD, QA, env, role fields, seat seeding (critic, readiness, comprehension) | Major | **Accept** | Rev 2 §6 |
| 14 | Wrong line anchors, token-file failure mode, cache key, lens location, TC and count arithmetic | Nit | **Accept** | Rev 2 |
| 15 | Defer Deep Search because no FE or automation catalog exists (zoom-out) | Major | **Partly**: phased, shipped behind an empty URL | Rev 2 §1 phases |
