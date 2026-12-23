# Triage, round 2: repository-task-pr

Reports: `repository-task-pr-{critic,readiness,security}-2.md`, on revision 2. No Blocker; two High. Section numbers are revision 3's.

| Finding | Raised by | Severity | Disposition | Note |
|---|---|---|---|---|
| The CI scanner misses events, filters, the default branch, write tokens, OIDC and own runners; the consent is dropped | SEC-1, SEC-2, critic, readiness | High / Major | PROPOSE FIX | GAOS no longer judges workflows. Any workflow refuses, at three commits, unless the operator names the repository (§3.3) |
| Try again skips the CI check | SEC-3, critic, readiness | Medium / Major | PROPOSE FIX | checked before the branch and before the pull request, on every try |
| A closed or merged pull request is a dead end | critic, readiness | Major | PROPOSE FIX | the state is read; closed and run again starts a new round |
| Recording a result needs the conditions for continuing | readiness | Major | PROPOSE FIX | two operations |
| Adoption underspecified | readiness | Major | PROPOSE FIX | §3.4 "Adopting" |
| §2 has no precedence; interrupted reviewer step on a Done card | readiness | Major | PROPOSE FIX | the first row that fits; a record with a number comes first |
| Phase 2 needs phase 3 | readiness | Major | PROPOSE FIX | reads, settings and names moved to phase 2 |
| Four changes without a check | readiness | Major | PROPOSE FIX | named in §5 and §6 |
| Outcomes of the mutation; node ids | critic | Major | PROPOSE FIX | two tables |
| The mutation is untried | critic | Major | DECLINE in part | A trial needs a real repository and a token with these rights, which only the operator can give. Both outcomes are now specified and visible, and the operator is told at approval |
| Nobody answers the reviewer's findings | critic | Major | PROPOSE FIX | the reviewer may request changes; BR-61 amended; the `agentAuthored` change of revision 2 is gone, and with it SEC-9 |
| The secret rule refuses ordinary code | critic | Major | PROPOSE FIX | narrower rule, measured on five repositories |
| Nobody has read the content; visibility | SEC-4 | Medium | PROPOSE FIX | private repositories only; the section says so. No diff (§7) |
| Another turn may alter the checkout | SEC-5 | Medium | DECLINE in part | the isolation is stated, the rest is L6. A listing at the end of every turn would guard only against jobs of the same worker that OQ-47 already covers |
| More paths to refuse | SEC-6 | Medium | PROPOSE FIX | |
| One token | SEC-7 | Medium | DECLINE | as in round 1; recorded as an accepted risk in D-154 |
| The writer can do too much | SEC-8 | Low | PROPOSE FIX | wrapped |
| Agent's pull request known only from the record | SEC-9 | Low | CONTEST | no longer applies: nothing depends on it |
| Title, paths, letter case, ignore file in HOME | SEC-10, SEC-11, SEC-12, critic, readiness | Low / Nit | PROPOSE FIX | |
| Blob read, token in the order, author, `By` | readiness, critic | Nit | PROPOSE FIX | |
