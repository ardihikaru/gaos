# notifications-cleanup, triage of round 1

Counts: comprehension B=0 M=4 N=5; critic B=0 M=5 N=5; readiness B=1 M=3 N=4; zoom-out B=0 M=2 N=3; security Critical=0 High=0 Medium=3 Low=3.
Isolation: a marker was planted in seven standing files; no report holds one, and the positive control did report two.
The Blocker was closed in the design (§4.4); no second round was run, and TC-1521 asserts the fix.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| One element with both verbs would clear on each edit (readiness, comprehension, critic) | Blocker, Major | PROPOSE FIX | §4.4: one element per request; TC-1521 asserts it |
| `change` swallows the click (critic, zoom-out) | Major | PROPOSE FIX | §4.4: `input` only, the button is never replaced |
| The count shown is not what is cleared (four; SEC-4) | Major, Low | PROPOSE FIX | `expect` is checked under the lock, 409 otherwise |
| The Timeline promise is false for AI manager notices (four; SEC-1) | Major, Medium | PROPOSE FIX | The popup names the exception; the loss is an accepted risk (§6) |
| Nobody can read who cleared (critic, comprehension; SEC-2) | Major, Medium | PROPOSE FIX | The last-cleared line. Counting the unread ones in the dialog: DECLINE, the bell shows it |
| "Since" is speculative (zoom-out) | Major | CONTEST | The operator's words: "add date since when"; quoted in §1 |
| Review now goes with the notice (comprehension, critic) | Major, Nit | PROPOSE FIX | §2 |
| Step 2 needs step 3 (readiness) | Major | PROPOSE FIX | §5 |
| Browser check without results (readiness) | Major | PROPOSE FIX | §5 table |
| Count route: total, bad input, failure (three) | Major, Nit | PROPOSE FIX | §3, §4.2, §4.3 |
| 0 as "no bound" (critic, readiness; SEC-3) | Medium, Nit | PROPOSE FIX | The date has a range |
| Body limit (SEC-5), alias (SEC-6) | Low | PROPOSE FIX | §4.1, §4.3 |
| Button id, empty page, singular, counts, tests to change, risks | Nit | PROPOSE FIX | §3, §5, §6 |
| Markup detail (zoom-out) | Nit | DECLINE | The Blocker shows it is needed |
