# inbox-item-timeline — comprehension review, round 1

Reviewer: `gaos-goldfish-comprehension`. Input: the design document and the rubric paths only.

# Comprehension review: `docs/designs/inbox-item-timeline.md` (revision 1)

## Paraphrase

### What this proposes

1. The public read-only page of an **inbox item** gets the same vertical stepper that policy cards already have. An inbox item is a question the QA tool or another client puts to the operator.
2. A new function, `buildInboxTimeline`, builds two or three rows from the `ExternalItem` projection:
   - the question arrived;
   - it is waiting, answered or expired;
   - for `qa-tools` items only, the answer is expected, sending, delivered or given up.
3. "Finished" is defined. A `qa-tools` item is finished when its delivery is `delivered` or `gave-up`. Any other client's item is finished when it is no longer open.
4. `roTimeline` gains `Failed`, `Heading` and `Since`. The existing poll route also answers for inbox tokens.
5. The shared template gains several things, for both kinds of stepper:
   - a state chip (`Berjalan`, `Selesai`, `Gagal`);
   - a tab-title mark;
   - a live-region announcement and a one-shot ring;
   - a red bar on first paint for a failed journey.
6. Hidden tabs poll every 30 seconds instead of stopping.
7. Three tests are added, TC-1178 is adjusted, and the counts, documentation and version move to v0.135.0. There is no store, event or schema change.

### How the existing system works, per this document

- A signed, expiring token opens one item at `GET /ro/{token}` with no login.
- Only a policy card has a stepper. It is server-rendered, then polled every 4 seconds, and polling stops while the tab is hidden.
- An inbox item's page shows its title, status, source and question, plus the answer and note once they exist.
- The item's state is folded from its events. An open item past its deadline is read as `expired`.
- A worker pushes answers for `qa-tools` items, with up to 5 attempts. Other clients poll for theirs.

I could paraphrase every section. I checked the main code claims against the repository, and they hold except where noted below. I did not open `.claude/rules/qa-test-plan.md` (off limits), so row 9 of section 4.5 is unverified.

## Findings

### The attempt counter never updates on an open page - Severity: Major
- Affected scope: section 4.1 row 3b; section 4.4
- Finding: Row 3b shows `percobaan N dari 5` in `Detail`. The poll script redraws only when `sigOf(d)` changes, and `sigOf` is built from label, state, time and delta, not detail (`dashboard/readonly_timeline.go:255`, `:307`). Between attempts only the detail changes, because row 3b has no time. An open page therefore stays on the old attempt number until delivery ends. The design does not mention `sigOf`, and no test in section 6 would catch this.
- Recommendation: State that `sigOf` includes `detail`. The initial signature read from the DOM (`:256-259`) must produce the same value, for example from a `data-detail` attribute. Add a script marker for it to TC-1530.

### The hidden-tab change leaves the line that stops polling - Severity: Major
- Affected scope: section 3 decision 5; section 4.4 item 6
- Finding: The design removes the early return in `tick` and says what happens when the tab becomes visible. It does not say what happens when the tab becomes hidden. Today the `visibilitychange` handler runs `else stop()`, which clears the timer (`:316`). An implementer who follows item 6 literally keeps that branch. Polling then still stops on hide, and the tab title never changes. The `30000` marker test would still pass, because that number is already in the script (`:312`).
- Recommendation: Specify the hidden branch: when hidden and not terminal, clear the timer and reschedule `tick` in 30000 ms. When terminal, do nothing. Replace the `30000` marker with one that exists only after the change.

### A canceled policy card would be shown as failed - Severity: Major
- Affected scope: section 4.2, `Failed` for a policy card; section 4.4 items 3 to 5
- Finding: `Failed` is `Terminal and status != StatusDone`. `finished()` also covers `StatusCanceled` (`dashboard/api_cards.go:228-230`), so a canceled card would get the red bar, the chip `Gagal`, the cross in the tab and "Selesai dengan kegagalan". Today only `FAILED` turns the bar red (`:292`). The document describes the change as a first-paint fix and does not mention cancellation.
- Recommendation: Decide the canceled case explicitly. Either set `Failed` only for `StatusFailed` and define a chip word for canceled, or state that canceled is deliberately shown as failed. Add a test for the chosen behaviour.

### Rows with a detail but no time start with a stray separator - Severity: Nit
- Affected scope: section 4.1 rows 2a and 3b
- Finding: Both rows have a detail and no time. The template and the script always put ` · ` before the detail (`:245`, `:273`), so the reader sees ` · batas ...` and ` · percobaan 2 dari 5`.
- Recommendation: Say that the separator is printed only when a time or delta precedes the detail, in both the template and `fill()`.

### Row 4 of the file list contradicts the paragraph below it - Severity: Nit
- Affected scope: section 4.5, row 4 and the closing paragraph
- Finding: Row 4 places the failed-first-paint assertion conditionally, in one of two files. The closing paragraph then overrides it, in a sentence that does not parse ("using a policy card driven to FAILED is not required"). `docs/designs/README.md` rule 6 asks that nothing be left undecided. The outcome also leaves the policy-card value of `Failed` without a planned test.
- Recommendation: Rewrite row 4 with the final decision only and delete the paragraph. Consider asserting `Failed` in `TestReadOnlyStepperLayout`, which already builds a failed card (`dashboard/policy_timeline_test.go:428-435`).

### Many line references are off - Severity: Nit
- Affected scope: sections 2, 4.1, 4.3, 4.4 and 5
- Finding: Several anchors do not match the file:

| Item | Document says | Actual |
|---|---|---|
| Heading and live region | `:249` | `:242` |
| Total line | `:254` | `:247` |
| `data-state` in the script | `:294` | `:292` |
| Status badge copy | `:295` | `:293` |
| Total sentence in the script | `:297` | `:295` |
| 410 branch | `:303` | `:302` |
| Empty chip rule | `:232` | `:227` |
| 95 percent cap | `:132-136` | `:134-138` |
| `roTimelineHTML` start | `:203` | `:199` |
| `<title>` in `readonly_link.go` | `:198` | `:199` |

- Recommendation: Re-anchor the references against the stated commit.

### Accessible names still say "tugas" on a question - Severity: Nit
- Affected scope: section 4.4 item 1; section 7 alternative 2
- Finding: Only the visible heading becomes variable. The labels `Kemajuan tugas` (`:242`) and `Langkah tugas` (`:244`) stay, so a screen reader calls the question a task.
- Recommendation: Make both labels neutral (`Kemajuan`, `Langkah`) or derive them from the kind.

### Text that limits the stepper to policy cards is not in the change list - Severity: Nit
- Affected scope: section 3 decision 6; section 4.5
- Finding: D-138 item 5 grants the stepper to "a policy card's read-only page" only. The design extends that, defines "finished" and changes hidden-tab polling, yet says it "rules nothing new". Three other texts also become incomplete:
  - `pustaka/docs/integrations/external-tasks-api.html:204` says the poll carries times, repository names and pull request numbers only;
  - the file header at `dashboard/readonly_timeline.go:3-6` says only policy cards have a stepper;
  - the field comment at `dashboard/readonly_link.go:188` says the same.
- Recommendation: Add the documentation page to section 4.5 and name the two comments in rows 1 and 2. Have the operator confirm that no decision-log entry is needed.

### Project terms and Indonesian labels are not explained - Severity: Nit
- Affected scope: sections 1, 3, 4.1 and 4.4
- Finding: "Policy card" is only described as a card that "follows a policy change"; its test, the `source:policy` label, is never given. D-138 has no link. Most Indonesian labels have no English gloss, so a reviewer cannot check that the wording matches the state.
- Recommendation: Define "policy card" once, link D-138 to `pustaka/docs/product/decision-log.html#d-138`, and add a gloss column to the 4.1 table.

## Sections with no findings

The worked examples in 4.1 follow from the stated rules. The baseline counts of 1518, 1337 and 1312 match `README.md`, and the new totals add up. The alternatives and non-goals are clear.

Counts: B=0 M=3 N=6
