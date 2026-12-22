# Comprehension review: aim-status-driven-turns

Document reviewed: `docs/designs/aim-status-driven-turns.md`. File references below are relative to that worktree. I ran no tests, and I could not check the claims about ai-manager's source.

## What this proposes

1. **One loop.** `follow` replaces `untilAnswered` and `pollWith`. It asks for the result first and posts only when ai-manager itself answers 404.
   - If nothing has been posted and ai-manager is unreachable, it gives up after 30 s ("nothing was sent").
   - If something was posted or accepted, it keeps asking until a ceiling, whose default rises from 660 s to 3600 s.
   - A 404 counts only when it carries ai-manager's `error` text.
   - Both give-up errors wrap `ErrGatewayUnreachable`, so the chain does not advance.
2. **One mapping.** `ended` turns the loop's outcome into an attempt or an error for the profile, repository and light-worker paths.
3. **Recovery.** `Resume` never posts. It looks for the newest chain step from `.s7` down to the base id and follows the first that is not 404. If all are 404, it looks once more after 2 s.
4. **Requeue.** A lost turn goes back to READY at once. A stored error ends the run as a supervised one would. The 660 s and 35-minute holds go.
5. **Records.** Seven new tests, amended tests, and D-150, which replaces D-060's waiting rule and answers OQ-30.

## How the existing system works, per this document

- Each turn is a POST with a deterministic request id, followed by polling. D-060 treats a 404 as "may still be running", so GAOS waits.
- An unanswered submit is repeated for up to 660 s.
- A turn that is still running at 660 s is given up, and the chain starts the next provider in the same workspace.
- After a GAOS restart, an unknown request holds its card until 660 s after its start, or 35 minutes on a light worker.
- Recovery polls only the base id, so it misses fallback steps.
- According to the author, ai-manager now stores its records on disk and re-attaches to jobs after a restart.

The GAOS claims match the code, except where a finding says otherwise. Every section could be paraphrased.

## Findings

### Recovery can miss a fallback step that is still in flight - Severity: Major
- Affected scope: §4, steps 1 and 2
- Finding: The second look happens only when every id answers 404. Suppose step 0 failed and GAOS stopped while the POST for `.s1` was on its way. The first look gets 404 for `.s1`, then finds step 0's stored failure and adopts it. The card ends FAILED while step 1 may be starting in the workspace. The document also does not say what happens when step 0 failed and step 1 was never sent. The rest of the chain is then silently dropped.
- Recommendation: Look again before adopting a stored failure, not only when all ids are 404. State that recovery does not continue the chain, and add a test for this race.

### Two seconds is an unlabelled assumption that now guards the workspace - Severity: Major
- Affected scope: §4, step 2; §5, row 2
- Finding: Requeueing is safe only if a POST in flight reaches ai-manager within one `PollEvery`. No evidence is given. The value is also a setting (`GAOS_AIM_POLL_MS`), so tuning the poll rate changes this safety margin. The GAOS client itself allows 30 s per call (`dashboard/aimanager.go:162`). If the POST lands later, the requeued card is a second writer, which D-060 forbids.
- Recommendation: Label the assumption and justify it, or use a fixed grace period based on a known bound and independent of the poll interval.

### "The first one that is not 404 is the turn" misreads gateway errors - Severity: Major
- Affected scope: §4, step 1
- Finding: A 401, 403, 429 or 500 that comes from the gateway, not from a stored result, is also "not 404". With bad credentials at boot, `.s7` answers 401 and is taken as the turn, and the run ends FAILED while the real turn may be running. The code says a gateway 401 and a worker's 401 look the same (`dashboard/aimanager.go:172-173`).
- Recommendation: Say which answers prove that a record exists. Say what recovery does with the others, 401 above all.

### A light worker is not rested after the ceiling - Severity: Major
- Affected scope: §2 "The ceiling"; §3; §4, last paragraph
- Finding: `restingLocked` rests a worker until 35 minutes after the run's start (`dashboard/lightworkers.go:185-190`). With a 60-minute ceiling, that time has passed when a run ends on the ceiling. The run ends as an attempt, so `restWorker` is not called either (`dashboard/runner.go:189-193`). The worker is free at once, although its turn may still be running. `lostTurnTime` is justified in the code by the 660 s limit, and the design does not revisit it.
- Recommendation: Define the rest after a ceiling, for example measured from the run's end, and add a test. Update the comment on `lostTurnTime`.

### "A refused request was not accepted" drops a case the code protects - Severity: Major
- Affected scope: §2, paragraph after the table; §3, removal of `sent`
- Finding: Today a light turn whose answer route returned any 5xx is treated as possibly running. If the plain submit then gets 409, GAOS polls (`dashboard/lightworkers.go:386-417`). `TestAnUnreachableGatewayRestsNobody` covers this (`dashboard/lightworkers_test.go:904-920`). In the new design, a 5xx with an `error` text falls through to the plain submit, and its 409 is returned as an error. The card fails while its own turn may be running. The claim that a refusal means "not accepted" has no evidence.
- Recommendation: Give the evidence that ai-manager never accepts a request and then answers 5xx. Otherwise ask `/result` once more before returning a 5xx or 409.

### A posted but unaccepted turn can hold a card for an hour - Severity: Major
- Affected scope: Status line; §2 table, "unreachable" row; §5, row 1
- Finding: The operator approved up to 1 hour for a turn that ai-manager **had accepted**. The table applies the ceiling to any turn that was posted. If ai-manager goes down between the GET and the POST, the card stays Running for up to an hour, even when the POST never got a connection. The code can prove that case with `errGatewayNotReached` (`dashboard/aimanager.go:170`), and a light turn returns at once on it today.
- Recommendation: Treat `errGatewayNotReached` from `post` as "nothing sent". For the ambiguous case, state the 1-hour wait and have the operator confirm it.

### The "no second writer" claim contradicts §9 - Severity: Major
- Affected scope: §2, last paragraph; §9
- Finding: §2 says no provider is started beside a turn that may run. §9 says the chain still moves on when ai-manager stopped waiting after 600 s and the worker's job goes on. That is a provider started beside a running turn.
- Recommendation: Limit the §2 claim to the ceiling and outage cases, and point to the remaining hole. Record it in D-150 and link OQ-47, which asks when an unwatched turn has really ended.

### The precondition has no check and no fallback - Severity: Major
- Affected scope: §1 "Precondition"
- Finding: The whole change rests on ai-manager's durable records. The document does not say how the operator confirms that the directory survives a redeploy, or what happens if it does not. GAOS would then requeue at once on a false 404. The source facts have file names but no lines or version, so a reviewer cannot confirm them, as the document admits.
- Recommendation: Give the exact check, for example that a known request id still answers after a redeploy. Say that the deploy stops if it fails, and name the ai-manager version that was read.

### The ceiling is undefined while `Resume` searches - Severity: Major
- Affected scope: §4, step 3; §2 "The ceiling"
- Finding: The ceiling "counts from the start of `follow`", but step 3 waits "until the ceiling" before `follow` starts. It is unclear which clock applies, whether `follow` then gets a fresh hour, and which error `Resume` returns when the time runs out. That error decides whether the card ends FAILED or returns to READY.
- Recommendation: Define one clock for the search and `follow` together, and name the error and the resulting card state.

### The list of amended tests is incomplete - Severity: Major
- Affected scope: §7 "Amended"
- Finding: `TestAnUnreachableGatewayRestsNobody` expects `errGatewayNotReached` from a submit that never connects (`dashboard/lightworkers_test.go:856`). It also fixes the POST counts after a lost reply (line 892) and the 409 case above. The design changes the first and may change the others, but the list names only TC-298, TC-1302 to TC-1305 and TC-1310.
- Recommendation: List this test and its case number, and state the new expected result for each part.

### Existing deadline overrides and repeated clocks are not covered - Severity: Nit
- Affected scope: §2 "The ceiling"; §5, last row
- Finding: Only the default changes, so a deployment that sets `GAOS_AIM_TURN_DEADLINE=660` keeps the old limit. The clock also restarts for each chain step and each GAOS restart, so a card can run longer than 1 hour.
- Recommendation: Tell the operator to check for an override, and state that the limit is per step and per process.

### "Nothing was sent" can be false on a later chain step - Severity: Nit
- Affected scope: §3, `errNothingSent`
- Finding: If step 0 ran and failed, and ai-manager is then unreachable for step 1, the card says nothing was sent. Step 0's failure is not shown.
- Recommendation: Word the message per step and include the previous step's error.

### Lost turns end differently, and the reason is not given - Severity: Nit
- Affected scope: §2 table, "404, accepted"; §4; §5
- Finding: A `request-lost` turn goes to READY in recovery but FAILED under supervision, and §5 shows only the first. §4 also keeps a 35-minute rest after `request-lost`, although §1 says nothing runs after a 404.
- Recommendation: Add the supervised case to §5, and explain both the difference and the remaining rest.

### Two "Today" and "as today" statements are not accurate - Severity: Nit
- Affected scope: §5, row 1; §3, callers
- Finding: A light turn that never connects fails at once today, not after 11 minutes (`dashboard/lightworkers.go:409-415`). `repositoryTurn` returns every submit error as an error today (`dashboard/repository_dispatch.go:101-103`), so using `ended` changes how its 5xx and 410 are recorded.
- Recommendation: Correct the row and state the repository change.

### The documentation change list misses two pages - Severity: Nit
- Affected scope: §6, `pustaka/docs` row
- Finding: `pustaka/docs/integrations/overview.html:136` and `pustaka/docs/assets/toc/integrations.js:47` both say polling lasts up to 660 s. Neither is listed, and "the register" is not named.
- Recommendation: Add both files, and name the register (`pustaka/docs/product/qa-test-plan.html`, if that is what is meant).

### Project terms are used without a definition or link - Severity: Nit
- Affected scope: "Terms"; §1 to §4
- Finding: "Rests", "the profile" as a place where cards run, "supervised", the card states, and OQ-26 and OQ-30 are not explained or linked. "D-19" in §6 is a BRD requirement, but it looks like a decision number such as D-149.
- Recommendation: Add one line for each to "Terms", with links to the decision log and the question register.

The problem statement, the reason for asking before posting, and the rejected alternatives are clear.

Counts: B=0 M=10 N=6
