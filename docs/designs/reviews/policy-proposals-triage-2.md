# Triage of round 2, `policy-proposals.md`

Reports on revision 2: `policy-proposals-critic-2.md` (K), `-security-2.md` (S). "§" is revision 3. Both agents run without project memory; the markers of round 1 were not planted again.

| Finding | Severity | Disposition |
|---|---|---|
| K, S SEC-3: a refused or failed review loses its gaps | Blocker, Medium | PROPOSE FIX: recorded before validation and the post (§4 step 4); a restart is recognised by card, path and line (§5) |
| S SEC-1: a detected injection is posted as a clean review | High | PROPOSE FIX: nothing is posted, the card is held (§3, §4 step 5) |
| K: an error discards the gaps already handled | Major | PROPOSE FIX: `Refused` per gap, no error (§5) |
| K, S SEC-2: a merge clears the new holds | Major, Medium | PROPOSE FIX: named reasons, two exempt (§4) |
| K: the severity label and TC-808 | Major | PROPOSE FIX: set as today, then again (§4) |
| K: an injected agent's pull request enters the loop; S SEC-4: the marker tells of a hidden flaw | Major, Medium | PROPOSE FIX: held before the post, marker unchanged (§4 step 6) |
| K, S SEC-9: prose and uncited text pass | Major, Low | PROPOSE FIX: only findings are posted; the `known` nil case is gone (§4) |
| K: two ids in one finding | Major | PROPOSE FIX: one rule (§4) |
| K: the hold messages reach no bell | Major | PROPOSE FIX (§5) |
| K: backtest order, a criterion that cannot fail | Major | PROPOSE FIX (§7) |
| S SEC-5: one review can flood | Medium | PROPOSE FIX: 10 new per review, one message (§5). DECLINE bulk dismiss |
| S SEC-6: a different bug is absorbed | Medium | PROPOSE FIX: each occurrence keeps its text (§5) |
| S SEC-7: no way to remove text | Medium | PROPOSE FIX: *redact* (§5). Reading by every account is stated in §6 and put to the operator |
| S SEC-8: one-click label | Low | PROPOSE FIX: empty field (§6) |
| S SEC-10: active HTML in the draft | Low | PROPOSE FIX: escaped, warned (§6) |
| S SEC-11, K: which product | Low, Nit | PROPOSE FIX (§5) |
| K: no catalog or unreadable | Nit | PROPOSE FIX: three answers (§4 step 2) |
| K: past 20 occurrences | Nit | PROPOSE FIX: stated (§5) |
| K: pattern, markers | Nit | PROPOSE FIX (§4) |

No Blocker or High finding is open.
