# inbox-answer-link — consolidated review, round 2

Design: `docs/designs/inbox-answer-link.md`, revision 2. Two lenses ran, the two whose round-1 findings changed the mechanism:

- `inbox-answer-link-critic-2.md` (B=0 M=3 N=6)
- `inbox-answer-link-security-review-2.md` (Critical=0 High=0 Medium=4 Low=2)

Both reviewers got the document path and the rubric paths only, and were told not to open `.claude/` or `docs/designs/reviews/`. The canaries of round 1 had been removed before; the isolation of these agent types was shown in round 1 (positive control YES, probe NO twice).

## Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The push to the QA tool carries no source, so a link answer looks like the operator's (critic, SEC-1) | Major | PROPOSE FIX | The push now carries the redacted source; BR-57 amended; the QA tool's receiver already reads an optional `source` (4.3a, risk 10) |
| The footer still says no write actions are available (critic) | Major | PROPOSE FIX | The answer state's footer drops that sentence; closing the form puts badge and footer back (4.5 steps 2 and 7); checked in the browser procedure |
| BR-57 keeps two sentences the change makes false (critic) | Major | PROPOSE FIX | Both reworded in 4.7 |
| SEC-2 the key stays in the address bar | Medium | PROPOSE FIX | The script removes the fragment and keeps the key for the tab only (decision 1, 4.5 step 1, risks 2 and 5) |
| SEC-3 the page runs under a policy with no script restriction | Medium | PROPOSE FIX | The page gets its own policy with a nonce per response (4.5); asserted in TC-1534 |
| SEC-4 an answer link outlives the credential that issued it | Medium | PROPOSE FIX | The key is bound to the asking client's token digest and the client must still hold the product (decision 1, row 6a, risk 4) |
| SEC-5 an unvalidated target id in the new log lines | Low | PROPOSE FIX | The inbox id pattern is required at mint and before the answer's log; ids are printed with `%q` |
| SEC-6 the reserved-word check is easy to pass and vague | Low | PROPOSE FIX | Unaccented letters only; a word is bounded by any non-letter, non-digit (row 9); cases in TC-1536 |
| The secret refusal can point at the wrong field (critic) | Nit | PROPOSE FIX | Name and note are screened separately (row 12) |
| Closing the form discards what was typed; a late failure writes to a removed node (critic) | Nit | PROPOSE FIX | The closed form stays readable; the hook waits for a submit in flight and is safe twice (4.5) |
| `answerBusy` adds a refusal without safety (critic) | Nit | PROPOSE FIX | Removed |
| Risk 6 omits the snapshot of an accepted attempt (critic) | Nit | PROPOSE FIX | Added |
| Adding the fragment to an open tab does nothing (critic) | Nit | PROPOSE FIX | `hashchange` |
| The browser procedure misses the refusal and retry paths (critic) | Nit | PROPOSE FIX | Step A8 |

Nothing is declined and nothing is contested. No Blocker in either report, and every fix is a narrowing of revision 2, so no third round was run. Still escalated from D-178, not built here: an edge rate limit and access-log redaction for `/app/ro/`.
