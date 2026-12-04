# Security review 2: `docs/designs/merged-pr-task-status.md` (revision 2)

`gaos-goldfish-security`, zero context. Condensed by the author; every title, severity and remedy is
the reviewer's own.

Counts: Critical=0 High=1 Medium=4 Low=5

| # | Finding | Severity | Triage |
|---|---|---|---|
| SEC2-1 | The token can cross a public plain-HTTP WhatsApp gateway in clear | High | PROPOSE FIX. A precondition refuses the link when the gateway is reached over public http. Mirroring D-131, there is an operator opt-in, `GAOS_WA_CONFIRM_LINK_OVER_HTTP=1`. The opt-in is shown in the WhatsApp status and is **put to the operator at approval** (rev 3 §5.1 step 3, BR-76). |
| SEC2-2 | Holding the link is the only proof of identity, yet the tracker records it as the person's | Medium | PROPOSE FIX. Rule 5 calls `mark_dev_done` a claim, and rule 6 makes the tracker record "the holder was not authenticated". After an accept, T1 goes to the person's own number (rev 3 §3.2, §5.6). |
| SEC2-3 | The assignee check is enforced only by the outside tracker | Medium | PROPOSE FIX. `Task.assignee_ids` is added, and GAOS refuses before calling (rev 3 §3.1, §4.2 step 6). |
| SEC2-4 | "Author only" can still reach a group | Medium | PROPOSE FIX (rev 3 §4.5, person destinations only; test 8) |
| SEC2-5 | The public page inserts HTML with attacker text; no `script-src` | Medium | PROPOSE FIX. `html/template` only, never `template.HTML` for external values, a strict CSP on the three routes, and a hostile-title test (rev 3 §5.4, test 25). |
| SEC2-6 | Accept does not check the binding it was minted under | Low | PROPOSE FIX. `ConfirmTask` holds code, product and connection, and a mismatch means `refused` (rev 3 §5.6, test 19). |
| SEC2-7 | The `web`-base check is a plain string prefix | Low | PROPOSE FIX. The base needs https, a host and a trailing `/`, and the scheme and host are compared exactly (rev 3 §4.7, test 26). |
| SEC2-8 | No body-size limit on the public POSTs | Low | PROPOSE FIX: `MaxBytesReader` at 1 KiB (rev 3 §5.4). |
| SEC2-9 | The person id's retention and the logging of the clicker's address are unspecified | Low | PROPOSE FIX for retention (step 0, `ClearPerson`). DECLINE dropping the address: it is the only trace of who used a link that writes on a person's behalf, and the reason is stated in rev 3 §5.6. |
| SEC2-10 | An editor or a sibling can redirect or stall the write | Low | PROPOSE FIX. Recorded as risk 6, and bounded by the GAOS-side assignee check (rev 3 §12). |
