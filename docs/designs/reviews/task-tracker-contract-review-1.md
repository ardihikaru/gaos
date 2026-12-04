# Review 1: `docs/designs/task-tracker-contract.md` (revision 1)

Four zero-context lenses: comprehension, zoom-out, critic and readiness. The findings are condensed by the author;
every title, severity and remedy is the reviewer's own.

**Isolation.**
- `grep -rn EGM-MARKER- docs/designs/reviews/` returned nothing.
- The CLAUDE.md probe was run as the skill describes:
  - the positive control (`general-purpose`) answered **YES**;
  - the goldfish (`gaos-goldfish-readiness`) answered **NO** before any tool call.

## Comprehension (B=0 M=8 N=8)

| # | Finding | Severity |
|---|---|---|
| C1 | The "old word goes to the group" fallback does not exist (`contacts.go:306-308`, `notify.go:191-192`, `wa.go:336-343`); the `UPDATE` runs after boot | Major |
| C2 | Rollback leaves contacts on `tracker` and loses write-backs of `task:` bundles | Major |
| C3 | The guard grep contradicts the `GAOS_TRACKER_` check and this document | Major |
| C4 | Bundle migration: merged rows are never polled, so bundles split | Major |
| C5 | `check-stacks.sh:303-305` rejects the directory | Major |
| C6 | "Same assertions" is false for TC-840/841/844; `thirdparty_test.go` is missing | Major |
| C7 | `main.go`, `contacts_view.go` and `handlers_thirdparty.go` are not in the change list | Major |
| C8 | `ListPeople`: active-only? `total`? The page cap? | Major |
| C9 | The QA tool sees new bundle keys | Nit |
| C10 | The §9 class counts sum to 69 | Nit |
| C11 | The marker is a tracker comment, at `:382` | Nit |
| C12 | The D-085 exception covers reports only | Nit |
| C13 | The cross-reference §15 is wrong; "that file" is ambiguous | Nit |
| C14 | Undefined terms | Nit |
| C15 | Old traffic records | Nit |
| C16 | Two profiles to one tracker bypass the pair rule | Nit |

## Zoom-out (B=0 M=5 N=5)

| # | Finding | Severity |
|---|---|---|
| Z1 | DNS hosts and system roots: no consumer needs them | Major |
| Z2 | Multi-connection machinery has no named consumer | Major |
| Z3 | `SetThirdParty` gains a parameter that only the handler needs | Major |
| Z4 | `ListPeople` paging is ambiguous | Major |
| Z5 | The contacts `UPDATE` runs after boot | Major |
| Z6 | The §9 counts | Nit |
| Z7 | TC-844 cannot keep its assertion | Nit |
| Z8 | Take the code from the rows instead of a deploy window | Nit |
| Z9 | OQ-44 is not addressed | Nit |
| Z10 | The tutorial's Go sketch is untested | Nit |

## Critic (B=2 M=8 N=9)

| # | Finding | Severity |
|---|---|---|
| K1 | Every identifier and the release collide with gitlab-forge's reservations | Blocker |
| K2 | The bundle migration splits live bundles (final and adopted rows never move) | Blocker |
| K3 | `destFor` never normalises: the old word goes to the gateway | Major |
| K4 | The `UPDATE` needs a restart; work is lost in the rebind gap; rollback is incomplete | Major |
| K5 | TC-965 contradicts TC-962 | Major |
| K6 | BR-70 is false as worded (GitHub, WhatsApp and others are called on their own APIs) | Major |
| K7 | v1 fixes a GitHub-only identity just as GitLab lands | Major |
| K8 | An unknown `TaskState` trips the breaker for every product | Major |
| K9 | `ListPeople` paging does not match the loop | Major |
| K10 | Missing files; the contacts datalist is undecided | Major |
| K11 | The marker is a tracker comment | Nit |
| K12 | The §9 counts | Nit |
| K13 | The wrong BR rows are named (BR-64 and BR-68, not BR-63) | Nit |
| K14 | Plaintext is allowed in production on loopback | Nit |
| K15 | Chip cases and "installed" are undefined | Nit |
| K16 | TC-955 mixes two set-ups; TC-954 does not check types | Nit |
| K17 | The operator's choices are not anchored | Nit |
| K18 | OQ-44 and OQ-45 | Nit |
| K19 | `tm`-prefixed identifiers; the orphaned stream; the guard is local only | Nit |

## Readiness (B=1 M=7 N=4)

| # | Finding | Severity |
|---|---|---|
| R1 | The TC-962 guard fails on TC-965's check | Blocker |
| R2 | The contact `UPDATE` does not reach the running process; rollback does not undo it | Major |
| R3 | Linked rows do not move with the bundle | Major |
| R4 | "Same assertions" is false; `thirdparty_test.go` is missing; TC-852 is wrongly listed | Major |
| R5 | No exact file allowlist | Major |
| R6 | The contacts datalist with several connections | Major |
| R7 | No phases or exit conditions; step 3 cannot be checked | Major |
| R8 | The chip, "not installed" and the no-connection entry are not verified; TC-966 has no command | Major |
| R9 | The §9 counts | Nit |
| R10 | `toc/guide.js`; compose `:215-218` | Nit |
| R11 | `ListPeople` active-only, `product_code` case, a missing directory | Nit |
| R12 | The orphaned traffic stream | Nit |

## Triage (revision 2)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| K1 | Blocker | PROPOSE FIX | Header: D-118, BR-73, OQ-46, TC-1004…TC-1023; the release is the next minor at merge; §16 overlap |
| K2, R3, C4 | Blocker / Major | PROPOSE FIX | §7 `MigrateBundleKeys` at start-up (any prefix other than `pr:`/`task:`, every row, unplanned only); TC-1014 |
| R1, K5, C3 | Blocker / Major | PROPOSE FIX | §4.3 drops the negative check; §9 describes the pattern without spelling it; phase 6 rewords this file |
| C1, K3 | Major | PROPOSE FIX | §7: `destFor` passes non-`tracker` values through `normalizeDestination`; TC-1009 |
| C2, K4, R2, Z5 | Major | PROPOSE FIX | §13 steps 5–6: rebind at once, then `UPDATE`, restart and verify; rollback restores files, reverses the update and restarts |
| C5 | Major | PROPOSE FIX | §4.3 `check-stacks.sh` branch; TC-1021 |
| C6, R4, Z7 | Major / Nit | PROPOSE FIX | §11 lists TC-840/841/844/845 old → new; `thirdparty_test.go`; TC-852 removed |
| C7, K10, R5 | Major | PROPOSE FIX | §6.1 lists every file with its action |
| R6, K10 | Major | PROPOSE FIX | §8: a union of the enabled connections, de-duplicated; TC-1018 |
| C8, K9, Z4, R11 | Major / Nit | PROPOSE FIX | §3.1: active only, stable order, `total` = what the pages hold, `active` dropped; §3.2 the 2,000 cap |
| Z1 | Major | PROPOSE FIX | §4.1 keeps the IP literal and the pinned CA |
| Z2 | Major | CONTEST | Per-product connections are operator decision 3 (2026-12-04, header). The cost is stated in §16 and the 16 cap is removed |
| Z3 | Major | PROPOSE FIX | §5.2: the handler checks; the Store signature is unchanged |
| K6 | Major | PROPOSE FIX | BR-73 is scoped to product-bound kinds |
| K7 | Major | PROPOSE FIX | `Person` reserves fields 9–19 for forge logins; GitLab routing is a non-goal |
| K8 | Major | PROPOSE FIX | §3.2 "unchecked" class; evolution rule; TC-1008 |
| R7 | Major | PROPOSE FIX | §12 phases with exit commands; §13 step 3 is a `SELECT` |
| R8, K15 | Major / Nit | PROPOSE FIX | TC-1016 (chip), TC-1011 (no-connection entry), TC-1022/1023 commands; "installed" is defined in §4.1 |
| C9 | Nit | PROPOSE FIX | §7 QA tool paragraph |
| C10, Z6, K12, R9 | Nit | PROPOSE FIX | §9 table sums to 68 and shows the arithmetic |
| C11, K11 | Nit | PROPOSE FIX | §1 |
| C12 | Nit | PROPOSE FIX | §9: D-118 is the authority |
| C13 | Nit | PROPOSE FIX | §9 names the file and §19 |
| C14 | Nit | PROPOSE FIX | §0 Terms |
| C15, R12, K19 | Nit | PROPOSE FIX | §7 traffic; §9 identifiers and the local-guard limit |
| C16 | Nit | PROPOSE FIX | §4.2: the deployer's responsibility, stated in the tutorial |
| Z8 | Nit | PROPOSE FIX | §6.4: the code comes from the rows. The window stays as a belt |
| Z9, K18 | Nit | PROPOSE FIX | §15 OQ-44 and OQ-45 |
| Z10 | Nit | PROPOSE FIX | §14: no server code in the tutorial |
| K13 | Nit | PROPOSE FIX | §9 names BR-64 and BR-68 |
| K14 | Nit | PROPOSE FIX | §3.2 "tests, or a local tunnel" |
| K16 | Nit | PROPOSE FIX | TC-1005/TC-1006 split; TC-1004 checks types and enum values |
| K17 | Nit | PROPOSE FIX | The header quotes the three decisions |
| R10 | Nit | PROPOSE FIX | §14 `toc/guide.js`; §4.3 `:215-221` |
