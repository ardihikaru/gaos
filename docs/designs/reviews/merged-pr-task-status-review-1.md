# Review 1: `docs/designs/merged-pr-task-status.md` (revision 1)

Four zero-context lenses reviewed revision 1: comprehension, zoom-out, critic and readiness. The
author condensed the findings below. Every title, severity and remedy is the reviewer's own.
Revision 1 was numbered D-130 and v0.88.0. Another session took both while this round ran, so
revision 2 is D-131 and v0.89.0.

**Isolation.**
- Canaries: one `EGM-MARKER-…` line was planted in each of the seven standing files before the run
  and removed after it. No canary value appears in any report.
- Positive control: a `general-purpose` agent with the exclusion off quoted the `rule-index.md`
  canary verbatim.

## Comprehension (B=0 M=9 N=10)

| # | Finding | Severity | Triage |
|---|---|---|---|
| C1 | `ResyncRow` calls `recordRow`, so a re-sync does trigger the write-back, on the HTTP request | Major | PROPOSE FIX: mark at the step in `AdvancePullRequest`, call only in the poll sweep (rev 2 §4.1–4.2) |
| C2 | No check that the task belongs to the bound product | Major | PROPOSE FIX: fresh `check` before the call, plus `product_code` in the request (rev 2 §3.1, §4.2.5) |
| C3 | Opting out of `pr:merged` sends T1/T3 to the group; existing contacts are opted out by default | Major | PROPOSE FIX: `pr:merged` goes to the author only, never to the group; it is not in `notifyKindDocs` (rev 2 §4.5) |
| C4 | The D-123 departure leaves BR-75 unamended | Major | PROPOSE FIX: BR-75 amended (rev 2 §6) |
| C5 | T2 and the tracker URL conflict with BR-68 and D-128(5) | Major | PROPOSE FIX: BR-68 amended in three places (rev 2 §6) |
| C6 | Storing the person's name and id contradicts BR-63 | Major | PROPOSE FIX: no name stored; the id is kept only while a confirmation is pending; BR-63 amended (rev 2 §5.2, §6) |
| C7 | With WhatsApp off, a token is minted that can never be delivered | Major | PROPOSE FIX: three checks before minting; a failed send clears the token (rev 2 §5.1) |
| C8 | "The token never reaches a log line" ignores the edge access log | Major | PROPOSE FIX: the token moves to the URL fragment and never reaches a server path (rev 2 §2, §5.4) |
| C9 | §3.2 assumes one tracker's workflow | Major | PROPOSE FIX: abstract work states defined as contract terms (rev 2 §0, §3.2 rule 4) |
| C10 | "Not ready" during an accept is both `error` and released | Nit | PROPOSE FIX: released only (rev 2 §5.6 table) |
| C11 | The interim outcome `accepting` has no page | Nit | PROPOSE FIX: an "in progress" state, and a stale accept older than 30 s may be used again (rev 2 §5.5–5.6) |
| C12 | The busy guard does not apply to a plain form | Nit | PROPOSE FIX: `confirm.js` posts with `fetch` and disables both buttons (rev 2 §5.4) |
| C13 | The `MergeNote` vocabulary is incomplete | Nit | PROPOSE FIX: a closed table (rev 2 §4.3) |
| C14 | The success line omits some outcomes | Nit | PROPOSE FIX (rev 2 header) |
| C15 | "Release status" and "deployment status" name the same thing | Nit | PROPOSE FIX: defined as aliases in §0 |
| C16 | The bell copy keeps an empty "()" | Nit | PROPOSE FIX: a separate bell text (rev 2 §4.4–4.5) |
| C17 | The `UNIMPLEMENTED` mapping changes the other methods too | Nit | PROPOSE FIX: a flag for `RecordMerge` only (rev 2 §4.6) |
| C18 | Handler wiring and the docs pages are missing from the change list | Nit | PROPOSE FIX (rev 2 §7 rows 13, 22) |
| C19 | Stale line anchors | Nit | PROPOSE FIX |

## Zoom-out (B=0 M=3 N=7)

| # | Finding | Severity | Triage |
|---|---|---|---|
| Z1 | The write skips the product check that every other write-back makes | Major | PROPOSE FIX (as C2) |
| Z2 | "A contact can switch it off" is false; the notice goes to the group | Major | PROPOSE FIX (as C3) |
| Z3 | The edge does not rate-limit `/m/`; the per-address limiter is the wrong tool | Major | PROPOSE FIX, in part: §8 corrected; the token in the fragment removes the log concern; a bounded per-source limiter with no instance bucket (rev 2 §5.7). The edge zone is DECLINED: it would add a manual edit to a shared box for a 258-bit token |
| Z4 | Seven store methods plus a separate claim | Nit | PROPOSE FIX: mark inside `AdvancePullRequest`; three methods; seven properties (rev 2 §5.3) |
| Z5 | `NotifyPRLink` duplicates `NotifyPR` | Nit | PROPOSE FIX: a shared `notifyPRCore` (rev 2 §4.5) |
| Z6 | A token is minted when it cannot be delivered | Nit | PROPOSE FIX (as C7) |
| Z7 | The contract's evolution rule is not updated | Nit | PROPOSE FIX: proto line 8 amended (rev 2 §3.1) |
| Z8 | `Task.status` carries no decision | Nit | PROPOSE FIX: dropped |
| Z9 | The non-goals miss merges past the poll window | Nit | PROPOSE FIX (rev 2 §13) |
| Z10 | A stale line reference | Nit | PROPOSE FIX |

## Critic (B=2 M=10 N=7)

| # | Finding | Severity | Triage |
|---|---|---|---|
| K1 | The PR author sets the write target, and it is never checked against the bound product | Blocker | PROPOSE FIX: `check` plus `product_code`, and the tracker requires the author to be an assignee (rev 2 §3.2 rules 1–2, §4.2.5–4.2.6) |
| K2 | The T2 link and its routing contradict BR-68 | Blocker | PROPOSE FIX (as C5) |
| K3 | The poll is not the single trigger | Major | PROPOSE FIX (as C1) |
| K4 | Opting out reroutes to the group; existing contacts are opted out | Major | PROPOSE FIX (as C3) |
| K5 | BR-75 is not amended | Major | PROPOSE FIX (as C4) |
| K6 | Storing the person id and name contradicts BR-63 | Major | PROPOSE FIX (as C6) |
| K7 | A refused method can latch the breaker for an hour | Major | PROPOSE FIX: 12 and 7 from `RecordMerge` map to a non-latching `nomerge` (rev 2 §4.6) |
| K8 | Multi-PR tasks are marked merged at the first merge | Major | PROPOSE FIX: wait for open siblings; one call and one token per task (rev 2 §4.2.2) |
| K9 | The token reaches the edge access log | Major | PROPOSE FIX (as C8) |
| K10 | Link delivery can dead-end | Major | PROPOSE FIX (as C7 and C11) |
| K11 | Handling of an unknown outcome contradicts D-118 | Major | PROPOSE FIX: `unchecked`, with no notice (rev 2 §4.3) |
| K12 | The busy guard cannot work with no script; a missing `action` is undefined | Major | PROPOSE FIX: a 400 that consumes nothing (rev 2 §5.4) |
| K13 | T1 is wrong for ALREADY | Nit | PROPOSE FIX: T1′ with `release_label` |
| K14 | The `MergeNote` vocabulary is incomplete | Nit | PROPOSE FIX (as C13) |
| K15 | Citation drift; no `Master` read in `afterMerge` | Nit | PROPOSE FIX (rev 2 §4.2.4) |
| K16 | Store signatures are inconsistent; replay is undefined | Nit | PROPOSE FIX (rev 2 §5.3) |
| K17 | `trCallTimeout` on the poll path | Nit | PROPOSE FIX: at most five calls per pass (rev 2 §4.2) |
| K18 | Rate limit and contract wording | Nit | PROPOSE FIX (as Z3 and Z7; rule 3 is labelled a tracker requirement) |
| K19 | No audit record of an accept | Nit | PROPOSE FIX: an accept log line with the source (rev 2 §5.6) |

## Readiness (B=0 M=10 N=5)

| # | Finding | Severity | Triage |
|---|---|---|---|
| R1 | The re-sync path calls the write-back | Major | PROPOSE FIX (as C1) |
| R2 | GAOS can write to another product's task | Major | PROPOSE FIX (as K1) |
| R3 | Contacts with a `NotifyOn` list are opted out and go to the group | Major | PROPOSE FIX (as C3) |
| R4 | `NotifyPRLink` is unspecified; the step order is undecided | Major | PROPOSE FIX (rev 2 §4.5, §5.1 numbered steps) |
| R5 | BR-68 and BR-75 also need amending | Major | PROPOSE FIX (as C4 and C5) |
| R6 | The change list is not path-exact | Major | PROPOSE FIX (rev 2 §7, one row per file) |
| R7 | No phases, exit conditions or verification commands | Major | PROPOSE FIX (rev 2 §10, §9 with 21 tests) |
| R8 | The store signatures are not exact; the `Result` flow is unstated | Major | PROPOSE FIX (rev 2 §5.3) |
| R9 | The busy guard cannot work as specified | Major | PROPOSE FIX (as C12) |
| R10 | BR-76's "never in a log" ignores the edge | Major | PROPOSE FIX (as C8) |
| R11 | A stuck `accepting` state | Nit | PROPOSE FIX (as C11) |
| R12 | The bell keeps "()" | Nit | PROPOSE FIX (as C16) |
| R13 | `afterMerge` needs a `Master` and a notifier | Nit | PROPOSE FIX (rev 2 §4.2.4; the notifier is `p.alert.nt`) |
| R14 | Status 12 changes the other calls | Nit | PROPOSE FIX (as C17) |
| R15 | Citations | Nit | PROPOSE FIX |

Every Blocker and Major got PROPOSE FIX, apart from the edge zone half of Z3, which is DECLINED.
Revision 2 went back for a second round.
