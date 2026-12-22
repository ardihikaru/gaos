## Paraphrase

**What this proposes**
- `GAOS_LIGHT_WORKERS` names gateway providers outside the AI profile, each with a number of places. It also caps light turns on the profile.
- A light card takes the unpaused worker with the most free places, then the profile, otherwise it waits.
- The choice is held in `starting` and copied to `Packet.Worker`. The turn then goes to that provider only, with no fallback.
- Failures pause a worker in memory, and a failed preparation chooses again.
- Answered questions resume on the worker that holds the session.
- Badge, log lines, deploy files and registers follow.

**How the existing system works, per this document**
- Light cards already get their own folder when the limit is above 1, but they still run on the profile's ordered chain.
- Every provider in that chain must prepare the folder.
- GAOS stops polling after 660 s, while a worker job may run for 30 minutes.

All sections could be paraphrased. The anchors I opened in `parallel.go`, `turns.go`, `board.go`, `vendors.go`, `aiprofiles.go` and `workspace.go` match. The D-148 and TC-1301 baselines and the 8 + 1 test arithmetic are consistent. Statements about ai-manager and the worker cannot be verified here, and the document labels them as assumptions.

## Findings

### Pruning cannot delete sessions on a light worker - Severity: Major
- Affected scope: §3.3, §5, §7
- Finding: `deleteSessions` (`dashboard/conversation.go:494-507`) deletes sessions only on Claude, Antigravity and providers in a saved AI profile. A light worker is outside the profile by definition, so its sessions are counted as `SessionsFailed` and stay on that machine after the operator prunes the card. The design does not mention this, and `conversation.go` is not in the change list.
- Recommendation: Allow configured light workers there, add the file and a test, and state what happens to sessions on a worker later removed from the setting.

### Other gateway errors have no pause, so a card can loop - Severity: Major
- Affected scope: §4 table
- Finding: The table covers preparation failure, two signatures and quota. The gateway can also return 403/423, 409, model-not-offered, or another 4xx (`aimanager.go:239-266`). `answered` does not convert these, so `turn` returns an error and `board.go:655` puts the card back to `READY`. The worker is not paused and its place is free, so it can be chosen again at once. The daily cap does not stop this: `apiClaimLocked` counts other cards, not repeated starts of the same one (`apidispatch.go:60-65`).
- Recommendation: Add a row for every other error from a light worker, with a pause and the card's resulting state, and test it.

### A lost turn can restart by itself after a GAOS restart - Severity: Major
- Affected scope: §4, second row and last paragraph
- Finding: The document says `request-lost` leaves the card `FAILED` until the operator retries, and that automatic restart is excluded because a review could post twice. That holds for a supervised turn. In boot recovery, `collectTurn` (`turns.go:226-250`) waits only until 660 s after the start, then moves the card to `READY`. The unattended pass can then start it elsewhere while the first job may still run, up to 30 minutes by §3.1.
- Recommendation: Describe the recovery path. Either hold the card for the 35-minute window or name the duplicate review as an accepted risk. Say whether recovery also pauses the worker.

### "Local" is defined only for a saved profile - Severity: Major
- Affected scope: §2, §3.3, §6
- Finding: The pool is off "while the profile is `Local` (`aiprofiles.go:474`)". With no saved profile, `egressTargetLocked` returns `s.target`, which has its own `Local` value (`aiprofiles.go:476`). `Screen` refuses a local-only policy only when that target is not local (`egress.go:567`). With a local target, no saved profile and a light worker configured, the packet passes as local and goes to another host.
- Recommendation: Define the condition as `egressTargetLocked().Local`, and test both cases in TC-1302.

### Two rules for "nothing is left" - Severity: Major
- Affected scope: §4, "Choosing again" and the `apiAutoPass` paragraph
- Finding: One sentence returns the last `prepareWait` when nothing is left. Another returns the §3.1 refusal when places are taken. The text also says `apiAutoPass` sees a `prepareWait` when "no place was left" on the profile, then that a full profile must not cause one. The mixed case is undecided: one worker fails preparation, the others are full, and the profile is full or set to 0. The result decides whether all the product's light cards leave the unattended pass for 10 minutes.
- Recommendation: Give one rule per case, including `profile=0`, and assert the mixed case in TC-1305.

### A one-place worker is out for 35 minutes, not 10 - Severity: Nit
- Affected scope: §3.1 loose turns, §4 second row
- Finding: `gateway-failed` also covers an unreachable gateway or a 5xx at submit, when no job may have started. The loose turn still holds the place until 35 minutes from the start, so the 10-minute pause has no effect on a one-place worker.
- Recommendation: State this, or do not count a turn whose submit was refused.

### A card that resumes in main: place or no place - Severity: Nit
- Affected scope: §3.1, §3.2, §3.4
- Finding: §3.4 says a card whose session is in the profile takes a `profile` place. §3.2 chooses only for cards that do not use main, and §3.1 counts only turns in a run workspace.
- Recommendation: Limit the §3.4 sentence to sessions in a run workspace.

### Worst-case start time is understated - Severity: Nit
- Affected scope: §4
- Finding: The example is three workers and one minute. The setting allows eight, so 160 s, plus up to 60 s on the profile. `dispatch` prepares before it returns, so the operator's board move waits that long.
- Recommendation: State the maximum, or cap the total.

### Path and undefined names - Severity: Nit
- Affected scope: header, §2, §6
- Finding: `schema/13-vendors.sql` is at `dashboard/schema/13-vendors.sql`, which breaks the document's own path rule. "The daily cap" and the worker's `WORKERS` are not defined.
- Recommendation: Fix the path and define both in a few words.

§8, §10 and §11 are otherwise clear, and the rejected alternatives are real.

Counts: B=0 M=5 N=4
