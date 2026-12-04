# Review 3: `docs/designs/merged-pr-task-status.md` (revision 3, D-132)

This round ran the critic, readiness and security lenses (security is filed in
`merged-pr-task-status-security-review-3.md`). The author condensed the findings; every title, severity
and remedy is the reviewer's own.

**Isolation.** Canaries were planted in the seven standing files and removed afterwards. No canary
value appears in any report.

**Operator rulings that came out of this round (2026-12-04):**
- (e) A multi-PR task is written after its last open sibling closes.
- (f) The link may travel over a public-http gateway only with the opt-in
  `GAOS_WA_CONFIRM_LINK_OVER_HTTP=1`.

## Readiness (B=1 M=9 N=5)

| # | Finding | Severity | Triage |
|---|---|---|---|
| R3-1 | Rows that a link covers but that hold no token expire on the next sweep | Blocker | PROPOSE FIX: one carrier per task; the other rows are `grouped` (terminal); step 0 looks only at rows with `ConfirmHash != ""` (rev 4 §0, §4.2) |
| R3-2 | `callMerge` cannot reuse `do`; gRPC 8 is not mapped | Major | PROPOSE FIX: `doRaw` split; full mapping table including 8 (rev 4 §4.6) |
| R3-3 | A re-sync can change a merged row's task code | Major | PROPOSE FIX: `MergeCode` frozen at the merge (rev 4 §4.1) |
| R3-4 | "Unknown is silent, already alerted" is not always true | Major | PROPOSE FIX: silent only when `Alerted == alertUnknownTask`, otherwise T3 |
| R3-5 | A people directory that has not loaded gives a final refusal | Major | PROPOSE FIX: the row stays pending |
| R3-6 | The env var never reaches production; the status-line claim is false | Major | PROPOSE FIX: compose and check-stacks items; status claim dropped (rev 4 §7 items 20–21) |
| R3-7 | An interrupted accept that later expires stays `confirm` forever | Major | PROPOSE FIX: step 0 also expires a stuck `accepting` |
| R3-8 | `notifyPRCore` does not say it checks `covers` | Major | PROPOSE FIX (rev 4 §4.5) |
| R3-9 | No restart test for the properties | Major | PROPOSE FIX: test 28 |
| R3-10 | The `nomerge` bell entry is undefined | Major | PROPOSE FIX: `nomerge` is no longer terminal; it pauses and stays pending (rev 4 §4.3, §4.6) |
| R3-11 | The phase 1 regex misses TC-1004 | Nit | PROPOSE FIX |
| R3-12 | `render.go` and asset URLs | Nit | PROPOSE FIX: no `render.go` change; `?v=` |
| R3-13 | An unusable `web` file's state | Nit | PROPOSE FIX: `webWhy` |
| R3-14 | Counts deferred | Nit | PROPOSE FIX: the forward range is stated |
| R3-15 | Line-6 fragment, empty label, budget start, pause lock | Nit | PROPOSE FIX |

## Critic (B=1 M=9 N=10)

| # | Finding | Severity | Triage |
|---|---|---|---|
| K3-1 | Confirm rows without a token have no lifecycle; unconditional patches race | Blocker | PROPOSE FIX: the carrier model, plus a CAS on every `SetMergeState` (rev 4 §4.2, §5.3) |
| K3-2 | A tracker without `assignee_ids` refuses every merge | Major | PROPOSE FIX: an empty list skips the GAOS check |
| K3-3 | `callMerge` ignores RESOURCE_EXHAUSTED and has no backoff | Major | PROPOSE FIX: a merge pause with backoff, checked by the sweep and by accept |
| K3-4 | `nomerge` is terminal, so merges are lost silently | Major | PROPOSE FIX (as R3-10) |
| K3-5 | Unknown → silent is false | Major | PROPOSE FIX (as R3-4) |
| K3-6 | The code is not frozen | Major | PROPOSE FIX (as R3-3) |
| K3-7 | Accept contradicts itself on release, readiness and the assignee | Major | PROPOSE FIX: a release keeps the person; readiness is split; accept re-checks assignees (rev 4 §5.6) |
| K3-8 | `mark_dev_done` widens the grant beyond (c) | Major | PROPOSE FIX: a separate grant and a tracker nonce; (c)+(d) reconciled in §1 |
| K3-9 | Deploy wiring and published docs are missing; the D-131 status claim is false | Major | PROPOSE FIX (as R3-6), plus the `task-tracker.html` sentences (item 23) |
| K3-10 | The budget can stall on the oldest groups | Major | PROPOSE FIX: `nextTry` backoff; a group starts only when 2 calls are left |
| K3-11 | Malformed token: 400 or 404 | Nit | PROPOSE FIX: 400 |
| K3-12 | Citations off | Nit | PROPOSE FIX |
| K3-13 | Phase 1 regex | Nit | PROPOSE FIX |
| K3-14 | The Success outcomes are not exhaustive | Nit | PROPOSE FIX |
| K3-15 | `covers` | Nit | PROPOSE FIX |
| K3-16 | A Contact whose destination is a group | Nit | PROPOSE FIX: bell only, with no fall-through |
| K3-17 | Multi-author groups | Nit | PROPOSE FIX: stated in §13 |
| K3-18 | Acting during an accept in flight | Nit | PROPOSE FIX: "in progress" |
| K3-19 | The `nomerge` bell is per product | Nit | Moot: there is no `nomerge` bell |
| K3-20 | An `http://localhost` public URL | Nit | PROPOSE FIX: https is required |
