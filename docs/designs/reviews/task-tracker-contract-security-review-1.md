# Security review 1: `docs/designs/task-tracker-contract.md` (revision 1)

Reviewer: `gaos-goldfish-security`, zero context. The findings are condensed by the author; every title,
severity and remedy is the reviewer's own. Counts: Critical=0 High=0 Medium=5 Low=4.

| # | Finding | Severity | Reviewer's remedy, in short |
|---|---|---|---|
| SEC-1 | Moving `RESOURCE_EXHAUSTED` out of the auth class undoes D-104's SEC-7: the reference tracker uses code 8 to block a peer after failed logins | Medium | Keep code 8 latched, or require lock-outs to use 7 or 16 |
| SEC-2 | Any admin can bind any product to any installed profile, so product B can use the credential meant for A | Medium | A deployer-owned `products` file per profile |
| SEC-3 | Pinning stops being mandatory (system roots when `ca.pem` is absent), and a DNS endpoint widens the dial surface | Medium | Require `ca.pem`, or an explicit opt-in; show the trust mode |
| SEC-4 | `check-stacks.sh:303-305` rejects the new directory; only `credentials` is permission-checked; symlinks are followed | Medium | An explicit directory branch, `Lstat`, and write-bit checks on every file |
| SEC-5 | The tracker's trust is implicit: it decides login → person → number, and it receives PR URLs | Medium | A "trust" row, and binding only vetted trackers |
| SEC-6 | The contract promises non-disclosure, but GAOS's public PR alert is an oracle | Low | Narrow the wording; record the oracle as accepted |
| SEC-7 | Endpoints and `unusable:` reasons are shown to every signed-in account | Low | Show them to admins only |
| SEC-8 | The runbook's `grpcurl` puts the credential on a command line | Low | Verify through Integrations; warn about shell history |
| SEC-9 | Alias sanitising is not stated; product codes are compared case-sensitively; the deny-list does not cover the profiles | Low | `sanitizeIDPart`; a case-insensitive pair; extend the deny-list |

## Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 | Medium | PROPOSE FIX | §3.2: code 8 stays in the auth class; `RESOURCE_EXHAUSTED` means "stop calling" in the contract |
| SEC-2 | Medium | PROPOSE FIX | §4.1 `products` file (required); §5.2 handler 422; §6.3 `ready` re-checks; TC-1011 |
| SEC-3 | Medium | PROPOSE FIX | §4.1 keeps today's rule: an IP literal, `ca.pem` required off loopback; DNS and system roots are non-goals (§16, §18) |
| SEC-4 | Medium | PROPOSE FIX | §4.3 `check-stacks.sh` branch; §4.1 `Lstat` and write bits; TC-1007, TC-1021 |
| SEC-5 | Medium | PROPOSE FIX | §3.2 "Trust" row. A validation-only switch is DECLINED: the operator binds its own tracker |
| SEC-6 | Low | PROPOSE FIX | §3.2 scope wording; §6.4 records the oracle as accepted (D-104 SEC-13) |
| SEC-7 | Low | PROPOSE FIX | §8: endpoint, reason and products are admin-only; TC-1017 |
| SEC-8 | Low | PROPOSE FIX | §13 step 1 and the tutorial: verify on Integrations; the `grpcurl` warning |
| SEC-9 | Low | PROPOSE FIX | §6.4 `sanitizeIDPart`, TC-1019; §5.2 case-insensitive pair, TC-1010; §4.3 deny-list `*.pr-*` |
