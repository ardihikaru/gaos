# Skeptical Architect review of `docs/designs/re-review-labels.md` (revision 1)

**Paraphrase.** A developer adds a GitHub label to ask for AI review round 2 or 3. GAOS plans the round and gives the reviewer its earlier findings. After a good re-review it dismisses its own "Request changes". Labels also mark AI-opened pull requests, and two pages gain a legend and a multi-label filter.

**Overall.** The root problem is real and the core (§4 to §6) fits it. `PlanReReview`, `renderFindings`, `prepare` and `stripMarkers` exist and are reused as described. The design is too wide around that core, and it leaves two behaviours undefined.

### The three-review limit contradicts the revision loop - Severity: Major
- Affected scope: §1 decision 2; §4 ("Both count towards the same numbers", "The most is two more runs"); §6 footer ("rounds 1 to 3")
- Simplicity rationale:
  - The loop plans round `k+1` while `k < ReviseCap` (`dashboard/prrevision.go:987-995`). The cap may be 10 (`dashboard/model.go:634`, BR-69), so one pull request can reach round 10.
  - The design shares the keys and the numbering but never says what happens from round 4 on. The footer is undefined there, while the previous-review part applies "from round 2 on".
  - A loop pull request in rounds 1 and 2 would also tell a developer to add a label "after you push a fix", although GAOS itself pushes the fix.
- Recommendation:
  - State that the limit of three covers label-requested rounds only, and that the loop keeps `reviseCap`.
  - Leave the "add the label" sentence out when the loop will answer the review.
  - Name the footer for rounds above 3, or say there is none.

### A good re-review can leave the block in place and tell nobody - Severity: Major
- Affected scope: §6 "The clear mark" and "Clearing", step 3 ("None: stop")
- Simplicity rationale:
  - The mark needs `Whole`. `diffWhole` answers false for any file without a patch, apart from pure renames and empty files (`dashboard/reviewverdict.go:27-53`). One binary or oversized file therefore means GAOS never clears the block.
  - The mark also needs the cached context, which a restart loses.
  - In both cases the developer reads a clean review on a pull request that is still blocked. The message to the default recipient covers only a GitHub refusal. This is the problem §1 set out to remove.
- Recommendation: Add one footer line when severity is below medium but the mark is withheld, for example "GAOS did not see the whole change; a maintainer must dismiss the earlier review." No new state is needed.

### The clear conditions repeat an existing judgement - Severity: Major
- Affected scope: §6 "The clear mark"; §12 row `rereview.go`
- Simplicity rationale:
  - `reviewVerdict` (`dashboard/reviewverdict.go:57`) already judges raw severity, posted severity, gaps, injection, unknown head, `Moved` and `Whole`. The design never mentions it.
  - Two lists of "can this review be trusted" will drift. The new list already omits `verdictUnread`'s empty-diff check.
  - The one real difference is that clearing accepts `low`.
- Recommendation: Take the evidence part (unread, moved, partial) out of `reviewVerdict` as one shared function and call it from both. Keep only the severity threshold separate.

### An `ai-assisted` label on the issue is outside the request and can stop a review - Severity: Major
- Affected scope: §2 table, row "`ai-assisted` on the issue of a repository card"; §12 row `repository_pr_run.go`
- Simplicity rationale:
  - Decision 4 says `ai-assisted` stays as it is. §1 names no problem with issues, and no page or filter reads an issue's label.
  - The write goes into step `label` of `after()`. There, an error returns before the reviewer is asked and before the AI review starts (`dashboard/repository_pr_run.go:414-441`). A cosmetic write could then stop a review, against §2's own rule that "a failure never stops a review".
- Recommendation: Remove it. If the operator wants it, record it as a decision and make it best-effort, outside the step's error path.

### The setup script duplicates what the application already does - Severity: Major
- Affected scope: §8; §12 row `deploy/setup-ai-labels.sh`; §13 test 1
- Simplicity rationale:
  - §2 says the first write to a repository ensures all six labels, "so a newly linked repository sets itself up". The poll reaches repositories that already have open pull requests.
  - The script holds a second copy of six names, colours and texts, plus a Go test whose only job is to keep the copies equal. §8 names no case that `ensureLabels` misses.
- Recommendation: Delete §8, the script and the parity test. If a token without label rights is the reason, say so, and document one `gh label create` line instead.

### The event path is a second trigger resting on an unproven dependency - Severity: Major
- Affected scope: §3 (`pr.labeled`), §4 ("The event calls it, and the poll calls it"), §10
- Simplicity rationale:
  - The design states as fact that Brain Town makes `pr.labeled`, with no anchor. The only file I found naming that event is this design. Today's default types are `pr.opened`, `pr.merged` and `pr.reviewed` (`dashboard/braintown_consumer.go:156`).
  - The design itself says "the poll alone does the work" without the event. The event adds a type, a field, a handler branch, an extra GitHub read, a two-writer race and deployment configuration.
  - The gain is a wait of up to 5 minutes, or up to an hour on a pull request older than 7 days.
- Recommendation: Ship the poll alone and add the event when the delay is shown to hurt. If it stays, cite the Brain Town change and its version, and list it as a precondition.

### Label repair needs a permanent "ever seen" history - Severity: Major
- Affected scope: §2 "The poll repairs"; §3 `LabelsSeen`; `schema/33`
- Simplicity rationale:
  - `LabelsSeen` exists only so that the repair does not put back a label a person removed. The repair mostly backfills `ai-initial-review`, which triggers nothing and repeats what the row's review chip says.
  - That costs a stored property, a merge rule and a one-time wave of writes on old pull requests.
- Recommendation: Store `Labels` only. Write `ai-initial-review` when the review is planned and accept a rare miss. For QA pull requests, write `ai-automation-worker` once, when GAOS creates the row (`dashboard/qajobs.go:542`).

### Two separable features share one release - Severity: Major
- Affected scope: §7, §12, §13 tests 12 to 14
- Simplicity rationale:
  - From §12 I count 4 new files and 29 changed files under `dashboard/` and `deploy/setup-ai-labels.sh`, before tests, docs and the other deploy files.
  - The part that gains a GitHub dismissal right (§4 to §6) needs none of the filter, legend, chip colours, header size or refresh changes. Bundled, a fault in the filter rolls back the review work, and the security-relevant part is harder to review.
- Recommendation: Split into two releases. The first holds the labels, the rounds, clearing, and the `chip` and `startRefusal` changes. The second holds the filter and legend. Decision 5 is still met.

### The board legend and filter go beyond the new labels - Severity: Nit
- Affected scope: §7 "What is offered", "The legend"; §12 row `labels.go`
- Simplicity rationale: Decision 5 can be read as covering only the six labels. The design also writes a sentence and a group name for each of the 20 card labels in `dashboard/labels.go:123-145`.
- Recommendation: Confirm the reading with the operator. If it means the six, drop the "Card labels in GAOS" legend.

### The label count behind the header limit is wrong - Severity: Nit
- Affected scope: §7 "The address" ("all 26 labels need up to about 700")
- Simplicity rationale: 20 card labels plus 6 makes 26, but §7 keeps the 5 severity labels out of this filter, so at most 21 can be chosen. By my count these encode to about 470 bytes as repeated `label=` pairs. The limit today is 1024 (`dashboard/board_page.go:38`), and the header also carries the other filters and the window.
- Recommendation: Correct the number, and show the worst-case total that justifies 2048.

### Implementation detail crowds out the architecture - Severity: Nit
- Affected scope: §7 (`labelChoice`, `values(key)`, `boardBusy`); §2 (`labelSpec`, `aiLabeler`)
- Simplicity rationale: Type names, accessor names and the comma-joined string are choices for the code. They hide the rules a reader must approve.
- Recommendation: Keep the behaviour (repeated `label=`, old links work, no refresh while the checklist is open) and drop the helper names.

**Solid sections**
- §4's rule that a round is planned under the store's lock with an idempotent key follows the existing pattern.
- Making `startRefusal` ask about the latest card fixes a real dead end (`dashboard/reviewoutcome.go:167`).
- §9's alternatives are fairly stated.
- BR-69 forbids dismissing today, and §12 lists its amendment.

Counts: B=0 M=8 N=3
