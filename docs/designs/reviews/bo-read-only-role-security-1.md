# Review round 1: bo-read-only-role.md, lens security (revision 1)

Reviewer: gaos-goldfish-security, zero context. Counts reported: Critical=0 High=1 Medium=4 Low=4.

Findings as the reviewer titled them (path and line only). The full text went to the author in the session; this record keeps title, severity and the author's disposition.

## Triage (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 A read-only line appended for an existing address is ignored, the account stays full-write | High | PROPOSE FIX | For a repeated address the most restrictive role wins; negative test; the guide says edit the line, do not append |
| SEC-2 The existing full-write account is not retired | Medium | PROPOSE FIX | No dedicated account was ever created: the earlier runs used the operator's own account; stated, and the script's documentation points at the read-only one |
| SEC-3 Test 4 does not see every GET route | Medium | PROPOSE FIX | Dropped; the existing runtime guard is the control |
| SEC-4 Unmarking turns live read-only sessions into write sessions | Medium | PROPOSE FIX | Fingerprint covers the role |
| SEC-5 New authorisation rule not recorded against BR-55 and D-028 | Medium | PROPOSE FIX | D-141 and BRD amendment |
| SEC-6 Plaintext password and backup stay on the host | Low | PROPOSE FIX | Backup location and mode, deletion stated; host copy is the operator's instruction |
| SEC-7 Step 3 prints the hash to the terminal | Low | PROPOSE FIX | The hash is piped, never shown |
| SEC-8 How the Phase 5 message is sent | Low | PROPOSE FIX | Mechanism named; no path or key in the message |
| SEC-9 Read-only and auto-fix admin precedence undefined | Low | PROPOSE FIX | Read-only wins; test |

## Re-triage note (author, after the facts were checked)

SEC-9 stays PROPOSE FIX but is narrowed: `autoFixAdmin(email)` has about twenty call sites that take only an address, so a code precedence would touch all of them. The gate refuses every write of a read-only session whatever the admin list says; what an address on both lists gains is the admin rendering of read views. The design adds a startup warning (a count, never an address) and a rule in the sign-in guide instead.
