# Security review 4: `docs/designs/merged-pr-task-status.md` (revision 4)

`gaos-goldfish-security` reviewed this with no prior context. The author condensed the report. Every
title, severity and remedy below is the reviewer's own.

Counts: Critical=0 High=1 Medium=4 Low=4

| # | Finding | Severity | Triage |
|---|---|---|---|
| SEC4-1 | With the opt-in on, the capability link crosses the public internet in clear, and the gateway credential travels with it | High | ESCALATE to the operator. Ruling (f) is restated in rev 5's header and in §12 risk 1. The restatement names the write made on the person's behalf, and says the gateway credential is equivalent to every live confirmation. The operator is asked to confirm (f) at approval, with the alternative of making the gateway private (TLS or WireGuard). |
| SEC4-2 | After a reject or a finished accept, the nonce stays both in the database and at the tracker | Medium | PROPOSE FIX. Every finished token gets `DropNonce`. A reject makes a best-effort void call. Rule 4 now says that a plain call carrying a nonce voids it. Risk 2 is corrected. |
| SEC4-3 | A write on someone's behalf can finish without the person being told | Medium | PROPOSE FIX. Rule 5 gains a replay clause. Step 0 skips an `accepting` younger than 30 s. On a CAS conflict after a successful call, T1 is still sent. When no number is usable, the bell keeps the line and the log names the alias (rev 5 §3.2, §4.2, §5.6). |
| SEC4-4 | Tracker-controlled text can carry a live link next to the real one | Medium | PROPOSE FIX. `defangDots` is applied to the title, the reason and the label in every WhatsApp line (rev 5 §4.4, test 18). |
| SEC4-5 | Risk 1 misstates the nonce as a second factor | Medium | PROPOSE FIX. Risk 1 is rewritten: holding the link is enough. |
| SEC4-6 | Nonce use under concurrency is not required to be atomic | Low | PROPOSE FIX. Rule 5 makes nonce use atomic. An accept has one 25 s deadline, inside the 30 s busy window. |
| SEC4-7 | A GitHub login can be renamed and reused | Low | PROPOSE FIX. Added as risk 7. The fix belongs in the tracker's verification. |
| SEC4-8 | `webWhy` and task links can surface the tracker's host | Low | PROPOSE FIX. `webWhy` is a fixed string. The web host shown to link holders is stated in §4.7. |
| SEC4-9 | The audit is a source-address log line with no retention rule | Low | PROPOSE FIX. The trust condition (D-106) and retention (the same as the container logs) are stated. The outcome is stored on the row as `ConfirmOutcome`. |
