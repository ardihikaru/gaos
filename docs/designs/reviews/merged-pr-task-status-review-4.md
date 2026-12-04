# Review 4: `docs/designs/merged-pr-task-status.md` (revision 4)

This round ran three lenses: critic, readiness and security. The security findings are in
`merged-pr-task-status-security-review-4.md`. The author has condensed the findings; every title,
severity and remedy is the reviewer's own.

**Isolation.** Canaries were planted in the seven standing files and removed afterwards. No canary
value appears in any report.

## Critic (B=1 M=6 N=7)

| # | Finding | Severity | Triage |
|---|---|---|---|
| K4-1 | The nonce gives no protection against a leaked credential or a compromised GAOS: the holder can mint nonces with a plain call | Blocker | PROPOSE FIX. The premise was wrong, and rev 5 restates it in §1 and in risk 2. The real controls are the separate grant, the tracker's history and the credential's permissions. The operator accepts the remaining exposure by granting `mark_dev_done`. Forge verification by the tracker is recorded as alternative 9. **ESCALATE to the operator at approval.** |
| K4-2 | The 60 s cooldown can never trigger | Major | PROPOSE FIX: one ordered state check, with the cooldown keyed on the `released:` prefix (rev 5 §5.5) |
| K4-3 | An accept can succeed at the tracker while GAOS records refused or expired, and nobody is told | Major | PROPOSE FIX: rule 5 adds a replay clause; step 0 leaves an `accepting` younger than 30 s alone; after a successful call, a CAS conflict still writes the outcome and sends T1 (rev 5 §3.2, §4.2, §5.6) |
| K4-4 | A PERMISSION_DENIED on development-done pauses every plain write | Major | PROPOSE FIX: `errTrackerNoDevDone` sets `devDoneOffUntil` and no link is minted while it holds; plain writes are not paused (rev 5 §4.6, §5.1 precondition 6) |
| K4-5 | The 24 h give-up breaks ruling (e) and the "one write" claim | Major | PROPOSE FIX: an open sibling waits with no limit (ruling (e)); the 24 h clock starts at the ready time; "one call per wait" (rev 5 §0, §4.2 steps 2–3) |
| K4-6 | Tracker-side failures reach developers and are invisible to the operator | Major | PROPOSE FIX: `MergeState` on the Integrations row; a give-up caused by `nomerge` or the credential goes to the bell only (rev 5 §4.6, §4.2 step 3) |
| K4-7 | GitLab rows are not excluded | Major | PROPOSE FIX: the mark requires `forgeOfEntry == forgeGitHub` (rev 5 §4.1) |
| K4-8 | `trCallTimeout` citation | Nit | PROPOSE FIX |
| K4-9 | Step 4 uses "carrier" before step 5 defines it | Nit | PROPOSE FIX: carrier is defined in §0 |
| K4-10 | Source of the task link and title | Nit | PROPOSE FIX: `taskCheck` gains URL and Title |
| K4-11 | Change-list gaps (template, TC-605, D-118 (1)) | Nit | PROPOSE FIX (rev 5 §7 items 18, 28, 29) |
| K4-12 | "Method and pattern only" | Nit | PROPOSE FIX |
| K4-13 | A reject is two writes | Nit | PROPOSE FIX: one locked write |
| K4-14 | Heading, T1 wording vs (b), rule 4's last sentence | Nit | PROPOSE FIX |

## Readiness (B=0 M=9 N=6)

| # | Finding | Severity | Triage |
|---|---|---|---|
| R4-1 | Step 3 (siblings) blocks step 4 (give-up) | Major | PROPOSE FIX (as K4-5) |
| R4-2 | Cooldown unreachable | Major | PROPOSE FIX (as K4-2) |
| R4-3 | "Stuck accepting" has no age; a click arrives during minting | Major | PROPOSE FIX: 30 s threshold; `UseMergeConfirm` requires `confirm`; conflict handling (as K4-3) |
| R4-4 | The notice cannot list the other rows once the carrier stays pending | Major | PROPOSE FIX: rows become `grouped` only when the carrier leaves `pending` |
| R4-5 | Source of the task link and title | Major | PROPOSE FIX (as K4-10) |
| R4-6 | Auth errors have no outcome in the sweep | Major | PROPOSE FIX: pending, with a 5-minute pause |
| R4-7 | Step 2 needs the person before readiness | Major | PROPOSE FIX: the live-link check moved after step 4 |
| R4-8 | The result contract of `UseMergeConfirm` | Major | PROPOSE FIX: a `ConfirmState` enum; the reason stored as `refused:<reason>` |
| R4-9 | Some changes have no verification line | Major | PROPOSE FIX: TC-605 amended; tests 3, 19 and 20 added; test 27 split by phase |
| R4-10 | Anchors | Nit | PROPOSE FIX |
| R4-11 | `doRaw` signature; where the traffic outcome is recorded | Nit | PROPOSE FIX |
| R4-12 | Hash index on prune and restore | Nit | PROPOSE FIX |
| R4-13 | Budget skip vs `nextTry` | Nit | PROPOSE FIX |
| R4-14 | Step 4 refers to "carrier" | Nit | PROPOSE FIX |
| R4-15 | Test-to-file mapping | Nit | PROPOSE FIX: each test names its file |
