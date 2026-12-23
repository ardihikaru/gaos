# Triage, round 2 (security and feasibility): merge-ok

Report: `merge-ok-security-review-2.md`, on revision 2. Section numbers are revision 3's. Revision 3 itself was not reviewed again: no finding was a Blocker, and each fix is the reviewer's own proposal.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 A finished review makes `start` fail forever | High | PROPOSE FIX | §3.2, row 2 no longer hides the rest, row 9 |
| SEC-2 `clean` by default | High | PROPOSE FIX | §3.3 fails closed on the raw text |
| SEC-3 The verdict is lost between post and record | Medium | PROPOSE FIX | stored in the record before the post |
| SEC-4 The watch and a click overwrite each other | Medium | PROPOSE FIX | `Rev`, busy records skipped, `Merged` kept |
| SEC-5 A GET that writes | Medium | PROPOSE FIX | the sheet writes nothing |
| SEC-6 Binary files and modes | Medium | PROPOSE FIX | §3.3 |
| SEC-7 `OK` survives a new run | Medium | PROPOSE FIX | §3.7 |
| SEC-8 Failing checks | Medium | PROPOSE FIX | `unstable` is not enough |
| SEC-9 The wrong person is recorded | Low | PROPOSE FIX | `merged_by` |
| SEC-10 Three parts cannot be built as written | Low | PROPOSE FIX | §3.2, §3.4, §5 |
