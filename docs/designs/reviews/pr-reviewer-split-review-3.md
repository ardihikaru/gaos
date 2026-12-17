# pr-reviewer-split: round 3 (readiness, security, critic) on P2 and P3, condensed record and triage

Revision 3 was reviewed. Counts: readiness B=0 M=11 N=7; security High=1 Medium=4 Low=4; critic B=1 M=10 N=9.
Condensed: each finding's claim and the author's triage; no secret text.

| # | Finding (lens) | Severity | Triage | Where addressed (rev 4) |
|---|---|---|---|---|
| 1 | The assignment fallback plans a card for a role nobody assigned, contradicting BR-61 (critic) | Blocker | **Accept, option (a)** | Rev 4 A1: a card is always re-roled to an assigned role; BR-61 stays |
| 2 | Search hits can reach public PR comments, alerts and stored prompts; the operator rule names the wrong audience (security) | High | **Accept** | Rev 4 P3: per-product opt-in, wider rule, echo guard |
| 3 | Automation-only repos and non-JS suites mis-route (readiness, critic) | Major | **Accept** | Rev 4 A2: `automationOnly` input; automation checks before extensions |
| 4 | CI files can be padded toward fe (security) | Medium | **Accept** | Rev 4 A2: CI files make the role auto when no be file |
| 5 | The ten role-literal sites and the switch arm at `bundles.go:255` have no test (readiness, critic, security) | Major | **Accept** | Rev 4 A3: sweep test and source-scan test |
| 6 | The call site cannot know the final role; `api_tasks.go:231` and the `fetchContext` wrapper missing (readiness, critic) | Major | **Accept** | Rev 4 A5 |
| 7 | No rollback story (critic) | Major | **Accept** | Rev 4 A6 and §8 |
| 8 | Query definition, response handling, helper signatures, mount, config tests (readiness, critic, security) | Major | **Accept** | Rev 4 A7 |
| 9 | P3's thesis is weak: a per-role query is a static catalog, and `kind=` on the catalog is cheaper (critic) | Major | **Accept as an open decision** | Rev 4 A8: P3 waits for an operator decision and the portal confirmation |
| 10 | Injection through hits; portal claims unverified (security) | Medium | **Accept** | Rev 4 A7 |
| 11 | `prReviewOpts.Role` duplicates `role`; anchors; counts; seeding confirmed; §2.2 stale (all) | Nit | **Accept** | Rev 4 A9 |
