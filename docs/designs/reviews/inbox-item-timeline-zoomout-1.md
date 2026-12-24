# inbox-item-timeline — zoom-out review, round 1

Reviewer: `gaos-goldfish-zoom-out`. Input: the design document and the rubric paths only.

I checked the design against the code at `29ec414`. The core is sound: one stepper fed by two sources, and no new store method. The three interaction changes to the shared script are where it goes wrong.

### The poll never redraws the attempt count - Severity: Major
- Affected scope: section 4.1 row 3b, section 4.4, section 6 TC-1530
- Simplicity rationale: The design treats the poll script as reusable for the new rows, but it is not.
  - `sigOf` (`dashboard/readonly_timeline.go:255`) compares only label, state, time and delta. `render` runs only when that signature changes (`:307`).
  - Row 3b carries its only changing value in `Detail` and has no time. Going from `percobaan 1 dari 5` to `percobaan 2 dari 5` therefore changes nothing in the signature, and the page keeps the old text.
  - Policy cards are little affected, because their steps normally change label, state or time as well.
- Recommendation: Either add `detail` to both signature builders (`:255` and the first-paint one at `:256-259`), or drop the attempt count from row 3b. Dropping it is smaller and also discloses less. If it stays, name the change in 4.4 and test it.

### Hidden-tab polling is cancelled by a listener the design leaves in place - Severity: Major
- Affected scope: section 3 decision 5, section 4.4 item 6
- Simplicity rationale: Item 6 changes the early return in `tick` (`:300`) and says the visible branch stays "as today (`:316`)".
  - The same listener's `else stop()` clears the timer when the tab becomes hidden. If only what is written gets implemented, a tab that the reader leaves never polls, and the tab mark never appears.
  - TC-1530 would still pass, because it only looks for the string `30000` in the page.
- Recommendation: If hidden polling is kept, specify the hidden branch: replace the pending timer with a 30-second one, unless the page is terminal. If it is dropped (next finding), this one goes away.

### Hidden-tab polling reverses a repository convention without weighing the smaller option - Severity: Major
- Affected scope: section 3 decision 5, section 5 risks 2 to 4, section 7
- Simplicity rationale: Its only purpose is to change the tab title while the reader is elsewhere.
  - The interval polls in the back office are gated on `!document.hidden`, for example `dashboard/templates/backoffice.html:1721`, `:1962`, `:2016`, `:2333` and `dashboard/templates/needs.html:207`, `:246`. The design does not mention this.
  - It also applies to policy cards, which the request did not cover.
  - Under risk 4, an item whose push is not configured never finishes. A link can live 30 days (`roMaxTTL`, `dashboard/readonly_link.go:28`), so one forgotten tab can make up to 86,400 requests (30 days at one per 30 seconds, before browser throttling). Each request folds the full event stream.
  - Section 7 never considers the obvious alternative: keep the pause and rely on the immediate tick on return, which `:316` already does.
- Recommendation: Keep today's pause. The title mark can still be set on first paint and on the tick at return. If the operator specifically wants a background signal, record that as the reason, add the alternative to section 7 and put a limit on hidden polling.

### A cancelled policy card would be shown as failed - Severity: Major
- Affected scope: section 4.2 (`Failed` for a policy card), section 4.4 items 3 to 5
- Simplicity rationale: `Failed` is defined as `Terminal` and `status != StatusDone`.
  - `finished` is true for DONE, FAILED and CANCELED (`dashboard/api_cards.go:228-230`). A cancelled card would get the red bar, the chip `Gagal`, a `✕` title and the announcement `Selesai dengan kegagalan`.
  - Today the script turns red only for `FAILED` (`:292`). The design presents this as a first-paint fix and does not mention the wider meaning.
- Recommendation: Define `Failed` for a policy card as `status == StatusFailed`. State which chip word a cancelled card gets, because `Selesai` would also be wrong.

### The shared-template fix has no policy-card test, and change row 4 contradicts itself - Severity: Nit
- Affected scope: section 4.5 row 4 and the paragraph after the counts
- Simplicity rationale: Row 4 gives a conditional location for the assertion, then a later paragraph overrides it. The override tests only an expired inbox item, so the policy-card `Failed` rule stays untested. A failed policy fixture already exists in `TestReadOnlyStepperLayout` (`dashboard/policy_timeline_test.go:428-435`).
- Recommendation: Delete the conditional text. Assert `Failed` and the rendered `data-state="failed"` on that fixture, and add a cancelled case. No new test function is needed, so the counts do not change.

### "Mengirim" is shown when nothing is being sent - Severity: Nit
- Affected scope: section 4.1 row 3b, section 5 risk 4
- Simplicity rationale: With the outbound not configured, the worker does nothing (`dashboard/inbox_worker.go:118-121`), yet the page pulses `Mengirim ke L` indefinitely. The design calls this "the truth of the item". It is also inaccurate during the back-off waits of up to one hour (`:36`).
- Recommendation: Use one label that is true in every pending case, such as `Menunggu terkirim ke L`. No configuration check is needed.

### More finishing signals and fields than the goal needs - Severity: Nit
- Affected scope: section 4.4 item 5, section 4.1 `Kind` values, section 4.2 `Heading`
- Simplicity rationale: Finishing already shows in the last step, the bar, the status badge, the total-time line and the new chip. The 400 ms ring adds CSS, script and a reduced-motion rule for no new information. The eight `Kind` values are read by neither the template nor the script. `Heading` never changes between polls, so the poll does not need it.
- Recommendation: Drop the ring. Keep `Kind` to what a reader uses, or say why it is needed. Leave `Heading` out of the JSON.

### Two accessible names still say "tugas" - Severity: Nit
- Affected scope: section 4.4 item 1
- Simplicity rationale: Only the visible heading becomes variable. `aria-label="Kemajuan tugas"` (`:242`) and `aria-label="Langkah tugas"` (`:244`) would describe a question as a task to a screen reader.
- Recommendation: Use neutral words, `Kemajuan` and `Langkah`. No new field is needed.

### Decision 6 understates what is being ruled - Severity: Nit
- Affected scope: section 3 decision 6
- Simplicity rationale: D-138 point 5 covers a policy card's page only. This design extends it, defines when an inbox item is finished (including `gave-up`) and, as written, changes polling for both kinds. "It rules nothing new" is not accurate.
- Recommendation: Add a short decision-log entry and put `decision-log.html` in the change list, or have the operator explicitly accept leaving it out.

### Many template line references are wrong - Severity: Nit
- Affected scope: sections 2, 4.1 and 4.4
- Simplicity rationale: The document pins its line numbers to `29ec414`, but several in `readonly_timeline.go` do not match.

| Item | Cited | Actual |
|---|---|---|
| Template constant | 203-320 | 199-320 |
| Heading | 249 | 242 |
| Total line | 254 | 247 |
| Failed state in script | 294 | 292 |
| Status badge | 295 | 293 |
| Total sentence in script | 297 | 295 |
| 410 handling | 303 | 302 |
| Percent cap | 132-136 | 134-138 |

- Recommendation: Re-derive the references.

**What holds up**
- **Reuse:** `ExternalItem` carries every time and state the steps need. The poll route, formatting helpers and template exist as described. I found no existing inbox stepper that this duplicates.
- **Arithmetic:** 1518 + 3 = 1521 cases and 1337 + 3 = 1340 Go tests follow from three new functions. The starting figures match `README.md:142-144` and `deploy/check-workspace.sh:118-134`. The register's check also holds: 1521 rows + 9 reserved = 1530, the new highest id.
- **Worked examples:** all four match the rules in 4.1.
- **Alternatives:** the four rejected options are fairly stated. The missing one is covered above.

Counts: B=0 M=4 N=6
