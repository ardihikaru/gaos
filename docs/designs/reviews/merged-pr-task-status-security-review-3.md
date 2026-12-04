# Security review 3: `docs/designs/merged-pr-task-status.md` (revision 3, D-132)

This is a condensed version of the `gaos-goldfish-security` report, written with no prior context.
Every title, severity and remedy is the reviewer's own.

Counts: Critical=0 High=2 Medium=3 Low=3

| # | Finding | Severity | Triage |
|---|---|---|---|
| SEC3-1 | `mark_dev_done` gives the integration credential an unchecked power to "act as any assignee", against decision (c) | High | PROPOSE FIX. Three changes. (1) A `NEEDS_DEV_DONE` answer issues a tracker nonce, valid for one use and 24 h, bound to the task and the person, and `mark_dev_done=true` requires it. (2) `mark_dev_done` is a grant the tracker can withhold separately. (3) §1 states how (c) and (d) fit together, and BR-63 names the second write (rev 4 §1, §3.1, §3.2 rules 3 and 5, §6). |
| SEC3-2 | The link can travel in clear over a public network through the opt-in | High | ESCALATE to the operator, who ruled (f): keep the opt-in, in the same shape as D-131. Recorded as an accepted risk (rev 4 §12 risk 1). Without the opt-in, the link is refused. |
| SEC3-3 | More copies of the token exist outside GAOS than BR-76 says | Medium | PROPOSE FIX. BR-76 and §12 now list the gateway store, the sender account's chat history, and the recipient's phone and backups. T1 after an accept carries an undo hint. A shortened lifetime is DECLINED: the operator fixed 24 h. |
| SEC3-4 | Unauthenticated POSTs have no edge or instance limit, and the lookup scans | Medium | PROPOSE FIX, in part. A hash→key index replaces the scan, and §5.7 notes that it depends on the D-106 proxy list. The edge zone and a global cap are DECLINED: lookups are index hits, and a global cap would let traffic lock out real users. |
| SEC3-5 | A code changed just before the merge can mark another task merged | Medium | PROPOSE FIX. `CodeBefore` is compared at the merge read: a change at that read becomes `codechanged`, which is refused with T3 (rev 4 §4.1). An earlier change remains an accepted risk, limited by the assignee check (§12 risk 6). |
| SEC3-6 | Accept can drive repeated outbound writes with no breaker | Low | PROPOSE FIX. The merge pause applies to accept, and a 60 s cooldown follows a release (rev 4 §4.6, §5.6). |
| SEC3-7 | A live link silently absorbs other authors' merges | Low | PROPOSE FIX. A row joins a live link only for the same person; any other person gets their own link (rev 4 §4.2 step 2). |
| SEC3-8 | The routes are registered everywhere; there is no stored audit record | Low | DECLINE. The routes are inert without a tracker (§8). The accept log line with the source is the audit trace, and the tracker's history is the record of the write. |
