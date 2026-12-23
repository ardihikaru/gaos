# Triage, round 2 (critic and security): re-review-labels

Reports: `re-review-labels-critic-review-2.md`, `re-review-labels-security-review-2.md`, on revision 2. Section numbers are revision 3's. No Blocker was found; the two High findings are fixed as the reviewer proposed, and in revision 3 a restart fails closed instead of trusting GitHub. Revision 3 was not reviewed again.

The operator was asked who may request a re-review (round 1, SEC-1) and chose: a triage account may ask, but only the label of an account with write permission lifts a block.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1; critic: cleared on silence | High, Major | PROPOSE FIX | §5, §6: every point is answered `fixed` or `open` |
| SEC-2 clearing trusts text others can edit | High | PROPOSE FIX | §5: points from GAOS's stored replies; no mark on GitHub |
| SEC-3 an untagged finding under `low` | Medium | PROPOSE FIX | §6 `reviewClears` |
| SEC-4 commits after a dismissal | Medium | DECLINE | §10, §11: as after any approval; the head is read again right after the dismissal |
| SEC-5 the hold ends before the new review | Medium | PROPOSE FIX | §4 "The old card" |
| SEC-6 the asker check can be blocked | Low | PROPOSE FIX | any `labeled` event by a writer counts; nothing of it is remembered |
| SEC-7 GAOS could ask itself | Low | PROPOSE FIX | §2, §6 |
| SEC-8 a login that reads as an operator | Low | PROPOSE FIX | §6 `github:login` |
| The build order | Major | PROPOSE FIX | §12 |
| Row 4: `not-target`, `cap`, and its input | Major | PROPOSE FIX | §4 |
| One early read blocks a request | Major | PROPOSE FIX | §4: only "no new commit" is remembered |
| A review that landed after an error | Major | PROPOSE FIX | §6 "A restart": told, not cleared |
| 16 KiB | Major | PROPOSE FIX | §5: no cut |
| Pages and rules that were missed | Major | PROPOSE FIX | §12 |
| 30 days, the poll's lock, the cost | Nit | PROPOSE FIX | Terms, §3, §10 |
| Labels of fix rows | Nit | PROPOSE FIX | §11, a stated limit |
| Outdated comments | Nit | CONTEST | review comments are no longer read |
