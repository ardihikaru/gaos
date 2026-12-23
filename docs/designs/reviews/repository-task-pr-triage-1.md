# Triage, round 1: repository-task-pr

Reports: `repository-task-pr-{comprehension,zoom-out,critic,readiness,security}-1.md`. Severities are the reviewers'. Findings that several reviewers made are one row. Section numbers are revision 2's.

| Finding | Raised by | Severity | Disposition | Note |
|---|---|---|---|---|
| Agent code reaches CI with secrets; the auto-fix's gate is not used | zoom-out, critic, SEC-1 | Blocker / High | PROPOSE FIX | `ciFiles` and `ciSecretsRisk` at both commits; a hit refuses (§3.3); threat, test, OQ-40 |
| Branch adoption contradicts rework and rollback | readiness, comprehension, critic | Blocker / Major | PROPOSE FIX | `-r2` branch, `findPR` first, stated result per case (§3.4) |
| Try again skips the checks | SEC-2, comprehension, critic | High / Major | PROPOSE FIX | conditions are checked under the lock before every write; `seen` against the stored digest; the commit's own list is shown |
| "Working" with no way out | comprehension, critic, readiness | Major | PROPOSE FIX | older than 2 minutes is shown as interrupted, with Try again |
| The clicker does not see the steps | comprehension, readiness | Major | PROPOSE FIX | the POST answers after the claim; the work runs in the background |
| "Closes" does nothing on a non-default base | comprehension, zoom-out, critic, readiness | Major | PROPOSE FIX | `Refs` and a sentence of its own |
| No rule for a step that cannot be stored | comprehension | Major | PROPOSE FIX | stored before the call; no store, no call |
| 404 has two meanings | comprehension, readiness | Major | PROPOSE FIX | error codes; a bare 404 is an old worker |
| `Linked: false` has two meanings; the record cannot express all states | comprehension, readiness | Major | PROPOSE FIX | `Link` with four values; §3.6 lists every code |
| Which worker answers for a pool | comprehension | Major | PROPOSE FIX | each allowed provider is one worker; the pool is refused (§3.2) |
| An E2E card may be planned too | comprehension | Major | PROPOSE FIX | said in §3.5; unchanged behaviour of every pull request |
| Ignored files break the limits; tree read cut at 4 MiB | zoom-out, critic, readiness | Major | PROPOSE FIX | git lists without entering ignored folders (tried); own limit for the tree |
| Branch then push is a needless step | zoom-out | Major | PROPOSE FIX | the branch is made at the commit; a plain branch is the fallback |
| The rejection of the existing writer is a strawman | zoom-out | Major | PROPOSE FIX | a second `ghWriter`; reused methods named |
| GAOS treats its own pull request as a person's | critic | Major | PROPOSE FIX | `agentAuthored` asks for the record (§3.5) |
| The section cannot appear in an open sheet | critic | Major | PROPOSE FIX | an empty section for every repository card; the live region is outside |
| Branch names reach the traffic trace | critic | Major | PROPOSE FIX | `heads` is followed by `{ref}` |
| The GitHub client is not named | readiness, comprehension | Major / Nit | PROPOSE FIX | the issue token's client for every call |
| Files missing from the change list; no phases | readiness, zoom-out, critic | Major / Nit | PROPOSE FIX | §5 |
| No time limit, cache or cap on the read | readiness, critic, SEC-8, zoom-out | Major / Medium / Nit | PROPOSE FIX | §3.3 "Cost" |
| Secret screen misses `github_pat_` and secret file names | SEC-3 | Medium | PROPOSE FIX | shared detector table; `isEnvFile` |
| Hidden Unicode | SEC-4, critic, zoom-out | Medium / Nit | PROPOSE FIX | `hasBidi` |
| Other CI, ownership and instruction files | SEC-5 | Medium | PROPOSE FIX | longer list, any letter case. Not one shared list with the auto-fix: that one also refuses `go.mod`, `*.sql` and `**/*auth*`, which a repository task may well change |
| Any writable account can publish | SEC-6 | Medium | PROPOSE FIX | `autoFixAdmin`, as for Review now |
| The event names the wrong person | SEC-7, comprehension, zoom-out | Medium / Nit | PROPOSE FIX | the clicker; `By` and `Retried` |
| A separate token; warn about unprotected branches | SEC-9 | Medium | DECLINE in part | The operator chose one token of one account, and the dashboard would read both files. A warning would show on every click, since the plan of the first repository's owner has no branch protection for private repositories. The requirement and an expiry go into `deploy/README.md` |
| The receipt shows the new field | SEC-10 | Low | PROPOSE FIX | left out |
| The grant is not a second factor; key rotation | SEC-11 | Low | PROPOSE FIX | described as a binding; a sentence for `bad-grant`. No separate purpose label: a holder of the key can compute either |
| Title in commit and pull request | SEC-12 | Low | PROPOSE FIX | §3.4 "Titles" |
| Hard links; git left running | SEC-13 | Low | PROPOSE FIX | §3.2 |
| Template logic larger than the need | zoom-out | Nit | DECLINE | The team's template has its description half-way down and reviewers read it there. The reason is now in the text |
| Check content only at the click | zoom-out | Nit | DECLINE | The operator should see a refusal before clicking; the cost is bounded by §3.3 "Cost" |
| Read-back and submodules | readiness | Nit | PROPOSE FIX | compared with the pinned tree plus the changes |
| Terms, branch name rule, brackets, counts, line references, GraphQL errors, helpers not named | several | Nit | PROPOSE FIX | |
