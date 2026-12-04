# Review 2: `docs/designs/merged-pr-task-status.md` (revision 2)

Two lenses reviewed revision 2: critic and readiness. They are the two lenses that raised round 1's
Blockers and most of its Majors. Comprehension and zoom-out found no Blocker in round 1, and their
Majors are all among the round-1 fixes. The author has condensed the findings; every title, severity
and remedy is the reviewer's own.

**Isolation.** Canaries were planted in the seven standing files before the run and removed after
it. No canary value appears in either report.

Revision 2 was numbered D-131. That number was taken on `main` while this round ran, so revision 3 is
D-132.

## Readiness (B=1 M=3 N=10)

| # | Finding | Severity | Triage |
|---|---|---|---|
| R2-1 | `MergePatch` cannot express the confirm-field writes: `ClearConfirm` empties the hash, so "used" and "expired" become unreachable; "the four confirm fields" is undefined | Blocker | PROPOSE FIX: explicit `ClearPerson`, `ClearUsed` and `ClearConfirm` flags, each listing the fields it clears; accept, reject and expiry keep the hash (rev 3 §5.3) |
| R2-2 | Step 4 cannot tell "off" from "retry"; `ready` is one bool for six causes | Major | PROPOSE FIX: four explicit checks in order (rev 3 §4.2 step 4) |
| R2-3 | The 24 h give-up names two causes but the text relies on it for all | Major | PROPOSE FIX: "whatever kept it pending" (rev 3 §4.2 step 3) |
| R2-4 | The notifier API cannot carry two texts or return the send error; the login source, the group-id Contact and the poller's notifier are undefined | Major | PROPOSE FIX: exact signatures, a definition of "person destination", `p.alert.nt` (rev 3 §4.5, §4.2) |
| R2-5 | Item 13 adds a server field that already exists | Nit | PROPOSE FIX |
| R2-6 | Proto line 6 still says PERMISSION_DENIED refuses the credential | Nit | PROPOSE FIX (rev 3 §3.1) |
| R2-7 | NOT_FOUND and INVALID_ARGUMENT from `RecordMerge` give a misleading notice | Nit | PROPOSE FIX (rev 3 §4.6 table) |
| R2-8 | The multi-PR wording disagrees with its test | Nit | PROPOSE FIX: the PRs are named (rev 3 §4.4) |
| R2-9 | The other rows of a group after an accept or expiry are unspecified | Nit | PROPOSE FIX (rev 3 §5.6, step 0) |
| R2-10 | The call budget and the group order are open | Nit | PROPOSE FIX (rev 3 §4.2 "Budget") |
| R2-11 | `cardID` is never given | Nit | PROPOSE FIX (rev 3 §4.4) |
| R2-12 | `trimLines` can cut the token line without anyone noticing | Nit | PROPOSE FIX: the link moves to line 2, and a test covers it (rev 3 §5.1 step 7) |
| R2-13 | Phases 3 and 4 have no exit commands; TC-1004's amendment is unstated | Nit | PROPOSE FIX (rev 3 §10, §3.1) |
| R2-14 | "258-bit" | Nit | PROPOSE FIX: 256 |

## Critic (B=0 M=12 N=7)

| # | Finding | Severity | Triage |
|---|---|---|---|
| K2-1 | "Never to the group" can still reach a group: a Contact with `@g.us`, or `""` becoming the pinned group | Major | PROPOSE FIX: only a person destination is sent; anything else is bell only (rev 3 §4.5); test 8 covers four Contact shapes |
| K2-2 | The token line can be cut by the 1000-rune cap | Major | PROPOSE FIX (as R2-12) |
| K2-3 | `RecordMerge` failures (HTTP 404, a timeout) still feed the shared breaker | Major | PROPOSE FIX: `callMerge` never calls `record` (rev 3 §4.6) |
| K2-4 | Proto line 6 contradicts rule 8 | Major | PROPOSE FIX (as R2-6) |
| K2-5 | Several outcomes leave the author with no message | Major | PROPOSE FIX: T3 for `skipped` and `expired`; a bell entry for `nomerge`; the Success section lists a "silent" outcome (rev 3 header, §4.3) |
| K2-6 | No step for expired confirmations; a crash after storing the token goes unnoticed | Major | PROPOSE FIX: step 0 and the `minting` state (rev 3 §4.2, §5.1) |
| K2-7 | "All its rows carry the same BundleKey" is false | Major | PROPOSE FIX: a sibling matches by code or by bundle key (rev 3 §0) |
| K2-8 | One call per task does not hold; two live tokens are possible | Major | PROPOSE FIX: one live link per task, and the accept writes every `confirm` row (rev 3 §4.2 step 1, §5.6) |
| K2-9 | The token is bound to a row, not to the task it names | Major | PROPOSE FIX: `ConfirmTask` stores code, product and connection at mint (rev 3 §5.1, §5.6) |
| K2-10 | A transient error is final in the sweep but retried on accept | Major | PROPOSE FIX: unavailable stays pending (rev 3 §4.3, §4.6) |
| K2-11 | After a crash the page shows "used", so the recovery cannot be reached | Major | PROPOSE FIX: a stale `accepting` shows as valid (rev 3 §5.5) |
| K2-12 | An accept answered ALREADY is reported as MERGED | Major | PROPOSE FIX: `already` with T1′ (rev 3 §5.6) |
| K2-13 | Item 13 field exists | Nit | PROPOSE FIX |
| K2-14 | 258-bit | Nit | PROPOSE FIX |
| K2-15 | `ClearConfirm` is ambiguous | Nit | PROPOSE FIX (as R2-1) |
| K2-16 | The alias is not sanitised | Nit | PROPOSE FIX: `sanitizeIDPart` |
| K2-17 | `ready` cannot tell off from pending; §8 contradicts §4.2 | Nit | PROPOSE FIX (as R2-2) |
| K2-18 | BR-68 and BR-73 amendments are incomplete | Nit | PROPOSE FIX (rev 3 §6) |
| K2-19 | `cardID`, the author source and the path prefix are unspecified | Nit | PROPOSE FIX (rev 3 §4.4, §4.5, `<base href>` in §5.4) |
| K2-20 | Risk 2 and the Success wording are inaccurate | Nit | PROPOSE FIX |

Revision 3 applies every finding.
