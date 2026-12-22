# Design review: `parallel-turns.md`, rev 4

The strongest argument against this design is about its main claim. It says dropping workspace reuse means there is no state left to protect. That isn't true in three places:
- **Main folder:** which live turns occupy it is still state, and the document derives it from the wrong facts.
- **Sessions:** a session stays bound to its run folder after the limit goes back to 1.
- **Handoffs:** these still pass between cards through the packet, whichever folder is used.

I checked the claims against the repository. I took statements about ai-manager and the worker as assumptions, as the document labels them.

### A live light card can sit in the main workspace while a main card is admitted beside it - Severity: Blocker
- Affected scope: §3.2 steps 3 and 6, §4.2 step 1, §9 step 3, TC-1260, TC-1263
- Finding and rationale: Step 6 decides whether another live card is a main card from its role, plus one exception for a card resuming an answer. Both fail for cards that are already live, so two agents can share the main folder. That breaks the §1 goal that main keeps "exactly the guarantee" it has today.
  - **The rollout restart.** At N = 1 a light card runs in main. §9 step 3 sets N to 2 and restarts. `recoverTurns` adopts the live turn and keeps it `RUNNING` (`dashboard/turns.go:184-218`). By role it is light, so a main card is admitted into the folder it is using.
  - **The resumed answer.** `answerResumesLocked` compares the question's attempt with the last run's attempt (`dashboard/questions.go:268-278`). Once `superviseRun` records the new run (`dashboard/runner.go:140`), the last attempt has moved on and the predicate becomes false. The card turns from main to light in the middle of its turn.
- Recommendation:
  - Classify a live card by the workspace it occupies, not by its role. Read the open run's `TaskRunRecord.Workspace`, where `""` means main (`freezePacketFor` sets an id only for design reviews, `dashboard/store_mem.go:1490`).
  - Store the class in the `starting` entry, and keep it until the run record exists. Treat an unknown class as main.
  - Add tests for a light turn adopted in main after a raise from 1 to 2, and for a main card started after a resumed turn's run is recorded.

### The cleanup job deletes folders that open questions still need - Severity: Blocker
- Affected scope: §4.5, §4.2 step 5, §9 step 2
- Finding and rationale: §4.5 deletes run workspaces after 7 days and empties the trash because "a question expires sooner than that". The opposite is true: `QuestionLifetime` is 30 days (`dashboard/questions.go:31`, D-066).
  - Light cards can ask, because every turn is sent with `AskUser: true` (`dashboard/adapter_aimanager.go:276`).
  - If a question is answered between day 7 and day 30, the asking folder is gone for good. `SyncWorkspace` then sees "not provisioned" and silently creates an empty folder under the same id (`dashboard/workspace.go:212-214`).
  - The conversation may be lost too, since `dashboard/workspace.go:17-18` says the worker keys transcripts by workspace id.
  - The job is a mandatory precondition, so following the document causes this loss.
- Recommendation:
  - Set the age above 30 days plus a margin, measured from last use rather than creation. Alternatively, have GAOS supply the list of folders that are safe to delete.
  - Redo the disk estimate for the longer retention.
  - For a resumed run workspace that no longer exists, define an explicit outcome: a new session with reason `lost`, not a silent empty folder.

### Rollback to N = 1 resumes sessions inside run workspaces but records them as main - Severity: Major
- Affected scope: §2 table row 2, §4.2 (its rules apply only when N is above 1), §9 Rollback and Downgrade
- Finding and rationale: "Nothing stored needs converting" is wrong for any light card that last ran in a run workspace.
  - At N = 1, `sessionForLocked` returns that run's session (`dashboard/turns.go:148`). The adapter then sends only the session id, without a workspace id (`dashboard/adapter_aimanager.go:282-287`).
  - The retry therefore runs in the old `-run-` folder, while the new run records an empty workspace, meaning main.
  - That folder is not re-synced, so the turn can run under an outdated or drifted Blueprint, against BR-39 and the "not used again" promise in §4.3.
  - If the worker then reports drift, `checkAfterTurn` marks the main workspace as drifted and blocks the desk (`dashboard/workspace.go:656-708`).
- Recommendation: At any N, if the last run's workspace is a run workspace, either resume there with the §4.2 preparation and record that id, or open a new session in main. For the downgrade, tell the operator to finish or cancel these cards first, since the old binary cannot apply the rule. Add a test for a change from 2 back to 1.

### Every failed preparation leaves a new folder, and the unattended pass retries every tick - Severity: Major
- Affected scope: §4.2 last paragraph, §3.4, §4.5, §6 "Folders fill the disk"
- Finding and rationale: Each start gets a new id, and `syncWorkspaceTo` keeps going after one provider fails (`dashboard/workspace.go:281-286`).
  - With one provider of the chain down, each try leaves a folder on every healthy one. `autoFixLoop` runs every 15 seconds (`dashboard/autofix.go:332-348`), so fast failures give up to about 5,760 folders per product per day on each healthy provider.
  - The daily cap does not help, because `AutoAt` is stamped only at the second claim (`dashboard/board.go:632-638`).
  - If the provider hangs instead, each try can hold that shared loop for 60 seconds, which also delays `autoFixPass` for every product.
- Recommendation: Keep the start's id for the card until a preparation succeeds, and record which providers it was provisioned on so the retry does not see them as foreign. Add a per-product backoff after `errPrepareWait`. Extend TC-1264 to assert a bounded folder count over repeated failures.

### One card's handoff still enters another card's packet - Severity: Major
- Affected scope: §0 (contamination between cards), §4.2, §6 first row
- Finding and rationale: Separate folders and sessions do not close the packet path.
  - `freezePacketFor` adds the newest handoff on the whole desk, from any card (`dashboard/store_mem.go:1572-1580`, `1389-1413`). Only repository tasks are limited to their own, after another card's error reached one in production (`dashboard/store_mem.go:1386-1388`).
  - A PR review reads untrusted pull request text, and its handoff can become the "previous handoff" of the next coding card. That is an injection path that needs no file access.
  - It exists today. Parallel turns make it more frequent, and make the source depend on which turn finishes first.
- Recommendation: Give light cards only their own earlier handoffs, and exclude light cards as a source for main cards. If this stays out of scope, say so in §6 and §10 instead of implying contamination is solved. Add a two-card packet test.

### The accepted security risk is described too narrowly, with a conditional mitigation stated as fact - Severity: Major
- Affected scope: §6 first row, §1 Goal, §4.4
- Finding and rationale: The operator is asked to accept this risk by approving, but the row understates it.
  - "Forks and strangers are already refused" is conditional for forks: `GAOS_PR_ALLOW_FORKS=1` admits them (`dashboard/prflow.go:75`, `1107`).
  - Test planners also read pull request titles and author notes (`dashboard/bundles.go:289-324`), but the row names only PR reviews.
  - The row covers only the coding folder. With full permissions on one host, a light turn could also reach another light card's live folder.
  - It contradicts the goal that main keeps "exactly the guarantee" it has today: no untrusted turn runs beside a coding turn at present.
- Recommendation: Cover both light roles and both targets. Refuse N above 1 while forks are allowed, or name the setting as a precondition. Reword the goal to "no other GAOS turn is assigned to main". Put the §11 light-only alternative to the operator as an explicit choice.

### The answer exception can bypass the session rules - Severity: Major
- Affected scope: §4.2 step 1, §7 "BR-45 is unchanged"
- Finding and rationale: The design resumes whenever `answerResumesLocked` holds. Today that check only overrides age rotation. The lost-session, provider-change and model-change checks run before it (`dashboard/turns.go:124-147`). Read literally, an answer given after the AI profile's primary provider changes would send the old session to a different provider, against BR-45.
- Recommendation: State that `sessionForLocked` runs first, and that the card resumes only if it returns a session and `answerResumesLocked` holds. Otherwise the card gets a new run workspace and carries the answer in its packet. Add the provider-change case to TC-1263.

### A reservation for a design review does not stop main cards - Severity: Nit
- Affected scope: §2 Waiting, §3.2 step 7, TC-1261
- Finding and rationale: Step 7 refuses only light cards. While a design review waits for the product to empty, `autoFixPass` can keep starting main cards until the 60 minutes run out.
- Recommendation: When the reservation belongs to a design review, refuse every other card.

### The run workspace id is defined two ways - Severity: Nit
- Affected scope: §4.1, §4.2 last paragraph
- Finding and rationale: §4.1 hashes the run id alone and says that makes each attempt unique. §4.2 later hashes the run id plus the start token. The signature `RunWorkspaceFor(productID, runID)` has no token.
- Recommendation: Define the input once in §4.1, with the token in the signature.

### The timing change uses a different source from the card totals - Severity: Nit
- Affected scope: §5 `workflowTiming`, TC-1268
- Finding and rationale: Card AI time is summed from status segments (`dashboard/timing.go:256-271`), not run intervals. A union of run intervals could change the figures even at N = 1, where §2 promises today's behaviour.
- Recommendation: Take the union of the AI-bucket segments instead.

## Sections that hold up
- **Admission:** two locked checks with a token are sound for concurrent starts, apart from the classification flaw above.
- **Egress:** screening the packet and the Blueprint files before any write follows BR-32.
- **Workspace ownership:** using the refusing sync for new folders follows D-122.
- **Drift event:** the fold leaves the desk alone on `WorkspaceProvisioned` (`dashboard/fold.go:445`), as claimed.
- **Identifiers:** D-145, OQ-47 and TC-1258 onward are free, and 11 Go tests plus 1 shell case match the table. I did not reproduce the 1083 Go test base; `dashboard/` alone has 1058 `func Test` lines.

Counts: B=2 M=5 N=3
