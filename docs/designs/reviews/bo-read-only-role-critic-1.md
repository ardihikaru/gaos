# Review round 1: bo-read-only-role.md, lens critic (revision 1)

Reviewer: gaos-goldfish-critic, zero context. Counts reported: B=0 M=7 N=6.

Findings as the reviewer titled them (path and line only). The full text went to the author in the session; this record keeps title, severity and the author's disposition.

## Triage (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The registers that say no roles are not in the change list | Major | PROPOSE FIX | Added |
| Removing the read-only mark turns leaked read-only cookies into write cookies | Major | PROPOSE FIX | The fingerprint of a read-only account covers the role; a normal account's is unchanged so nobody is signed out by the release |
| The refusal is not what the UI shows; Notifications gets a 403 on every view | Major | PROPOSE FIX | HX-Request gets the existing 422-style toast; the notices exemption; board.js 403 message is a stated non-goal |
| Test 4 cannot be implemented as written | Major | PROPOSE FIX | Dropped |
| Appending to the users file can wipe the operator account; backup and restart undefined | Major | PROPOSE FIX | Ensure a trailing newline; backup outside deploy/stacks, mode 600; exact restart; check the existing operator still signs in |
| A permanent account with a plaintext password on the host weakens the earlier mitigation | Major | PROPOSE FIX | Stated trade-off: read-only, host copy by the operator's instruction, removal documented |
| Phase 5 relies on a notifier that does not exist as a command | Major | PROPOSE FIX | Operator action; mechanism named |
| product.semver; README twice; lockout; Risk 1 cite; Phase 3 probes; account name; whitespace; HEAD/OPTIONS | Nit | PROPOSE FIX | All applied |
