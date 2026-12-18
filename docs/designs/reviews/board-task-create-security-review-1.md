# Repository task intake, security review round 1

Counts: Critical=0 High=5 Medium=1 Low=0

| Finding | Severity | Disposition | Revision |
| --- | --- | --- | --- |
| Secret path was outside existing repository safeguards | High | PROPOSE FIX | Adopt the prod.pr-* naming convention and verify the exact ignore match and mount. |
| A stolen classic PAT would retain privileges beyond the GAOS repository allowlist | High | ESCALATE | The supplied credential has repo and additional scopes. Operator credential decision needed. |
| A volatile backend can lose committed receipts after a GitHub write | High | PROPOSE FIX | Publication requires ArcadeDB and a durable claim. |
| A write session can send unlimited fresh requests | High | PROPOSE FIX | Durably cap admissions and retries and serialize outbound issue writes. |
| Replay checked only once and existing wrapper fails open on error | High | PROPOSE FIX | Use a fail-closed live-mode check at admission and inside each claim. |
| A copied issue-body marker could link the wrong issue | Medium | PROPOSE FIX | Verify the original writer identity, exact target and server-generated marker and refuse reconciliation of live claims. |

The later request adds operator-triggered model runs from selected branches.
That expanded workspace and dispatch surface requires its own security review.
