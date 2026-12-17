# Review round 1: board-menu-browser-acceptance.md, lens security (revision 1)

Reviewer: gaos-goldfish-security, zero context. Counts reported: Critical=0 High=1 Medium=2 Low=6.

Findings, as the reviewer titled them (path and line only, no secret text). The full text was returned to the author in the session; this record keeps title, severity and the author's disposition.

## Triage (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 No-change guarantee covers one path; self-test hook injects JS into a signed-in session | High | PROPOSE FIX | Method-based abort; named click; hook limited to loopback or second opt-in, .js regular file |
| SEC-2 A wrong password cannot lock an account out is false | Medium | PROPOSE FIX | Reworded, Retry-After printed, dedicated account |
| SEC-3 Script account is a full-write credential; non-admin suggests a lesser privilege | Medium | PROPOSE FIX | Dedicated account, removed afterwards; read-only role ESCALATED (not in this change) |
| SEC-4 Sanitiser misses C1 controls and bidi overrides | Low | PROPOSE FIX | Allow-list filter |
| SEC-5 Session cookie can outlive the run on disk | Low | PROPOSE FIX | TMPDIR under the trapped dir, browser closed in finally, residual risk stated |
| SEC-6 Inherited environment can log the password or load code | Low | PROPOSE FIX | unset DEBUG PWDEBUG NODE_OPTIONS NODE_DEBUG, asserted in check-stacks |
| SEC-7 npm package pinned by version only | Low | PROPOSE FIX | npm pack plus sha512 constant (registry dist.integrity verified) |
| SEC-8 URL validation lets userinfo, query, fragment through | Low | PROPOSE FIX | Tightened regex; value never echoed |
| SEC-9 Published rows must not name instance, product or account | Low | PROPOSE FIX | Placeholders only (section 4) |
