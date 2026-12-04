<!-- Round 1, 2026-12-04. Lens: comprehension. Target: docs/designs/review-alert-detail.md (rev 1). Verbatim reviewer output. -->

## What this proposes

1. **A filter for findings, `reviewAlertFindings(body, budget)`, added to `dashboard/prreview.go`.** It strips GAOS markers from the review body, then splits the body into numbered items. It reads each item's last `(severity)` tag and keeps the items tagged `high` or `critical`, in their original order.
   - If no item has a tag, or the body has no items, it uses the whole body.
   - If items are tagged but none is high or worse, it returns a fixed line: "(the findings are on the pull request)".
   - Output is cut on item boundaries to fit a rune budget, with an "… and k more" line. A first item that is too long on its own is clipped.
2. **A new sender, `notifier.NotifyDesignated`, in `notify.go`.**
   - It raises the one-line bell notice first.
   - It then applies the same gates as `Notify`: WhatsApp is on, the product is covered, and the kind is neither quiet nor bell-only.
   - It looks up the product's `*` contact and ignores that contact's `NotifyOn`. It resolves the destination through `destFor`. If there is no `*` contact or no usable destination, it falls back to the group and logs that.
   - The message is the headline and card id, then the links, then a `Findings:` line, then the filtered findings. It is capped at 3500 runes and the result is recorded as a `ContactNotified` event.
3. **In `wa.go`, `Send` becomes a wrapper over a new `sendMax(max)`.** Only the new sender uses the new 3500 cap (`waMaxAlertText`). Every other sender keeps 1000.
4. **Wiring.** `prReviewer` gains an `alert` hook, set in `main.go`. In `afterRun`'s high-or-worse branch, `notifyIf` is replaced by `alert(..., rv.Body)`. Medium, low and held reviews are unchanged.
5. **Paperwork.**
   - New help text for `review:high` on the Contacts page.
   - A D-130 entry that amends D-109 and D-110, and an amendment note on BR-68.
   - One sentence in the `notify.go` header comment.
   - Version v0.88.0.
   - 7 new tests and 2 edited tests, plus the matching QA-plan rows.

## How the existing system works, per this document

- After the reviewer posts, it branches on severity. A `high` or `critical` review sets `LabelPRReviewNeedsManual`, keeps the card in Review, and sends one line through `Notify`.
- `Notify` routes that line through `route`: the PR author's contact if it wants the kind, otherwise the author's tracker number, otherwise the group. There are no findings in it, by D-109's design.
- The default recipient `*` currently gets only lines with nobody behind them, and only if its `NotifyOn` wants the kind.
- The gateway trims every message to 1000 runes, line by line.
- A body that trips the secret detectors is held and gets only the bodiless `review:needs-manual` line.
- The boot sweep skips cards already labelled needs-manual, so a crash between setting the label and sending loses the alert.

I checked most of the cited anchors and they are correct, including `prreview.go:24/27/29/129-155/283/381/406-412/482-487`, `notify.go:206/234/245-250/260`, `contacts.go:72-86/105-121/138/307/332/341`, `wa.go:49/416` and `main.go:596`. The exceptions are listed in the findings below.

---

### The "always reaches `*`" promise silently fails when the product is not covered by the WhatsApp group - Severity: Major
- Affected scope: Success criterion; §3.2 step 2; §1 "must always reach the product's designated WhatsApp number"
- Finding: `NotifyDesignated` returns early when `!n.wa.covers(t.DeskID)`. `covers` (`wa.go:313-315`) is "the pinned group is linked to this product". So a product that has a `*` contact but is not in the group's product list gets no WhatsApp alert at all. The same happens when the notifier has disabled itself (`wa.go:306-309`, the pinned group is missing from the device). The design calls the gate cosmetic ("only keep the entry points consistent"), but that is only true of the quiet and bell-only checks, not of `covers`. The Success line ("exactly one WhatsApp message goes to `*`") and the operator's "always" are therefore not met in these cases, and the document does not say so.
- Recommendation: Decide one of two things and write it down. Either the alert to `*` still sends when the product is not covered (the default recipient is a per-product registration, independent of the group), or the "always" is limited to covered products. If limited, add that to the Success line and to §7, and log the skip.

### Taking the last `(severity)` in an item can drop a critical finding - Severity: Major
- Affected scope: §3.1 step 3
- Finding: The contract's own example puts the tag before the `Reason:` clause ("…no upper bound (medium). Reason: …", `prreview.go:130`). Taking the *last* match in the item means a reason like "Reason: this escalates an earlier (low) issue" retags a critical item as `low`, and the item is excluded. Because other items are tagged, the fallback never fires, so that critical finding disappears from the alert without anyone noticing. Continuation lines are also part of the item, which makes such a stray match more likely.
- Recommendation: Specify the tag as the last match *before* the first `Reason:` in the item, falling back to the last match only when there is no `Reason:`. Alternatively, treat an item as high if it contains any high or critical tag. Add a table row to `TestReviewAlertFindings` for the case.

### Unchecked claim that the D-128 visibility rule still holds - Severity: Major
- Affected scope: §3.2 step 1 ("BR-68's D-128 amendment still holds…"); §3.6
- Finding: Two texts set the rule this has to meet:
  - D-128 (5), at `decision-log.html:2273`: "every back-office account can read it, so nothing only its recipient may see is ever sent through the notifier".
  - BR-68 (`brd.html:1313`): "every line is also kept in GAOS as a notice every back-office account can read".

  The new WhatsApp text holds findings that the notice does not. The design argues they are readable "on the card and on the pull request", but:
  - It gives no `file:line` showing that the card view shows the review body to every back-office account.
  - It admits in §7 that repositories may be private, and a back-office account need not have forge access.

  D-130 is listed as amending D-109 and D-110 only, not D-128.
- Recommendation: Either anchor where the card shows the review body to every back-office account, or name D-128 (5) among the decisions D-130 amends and rewrite the BR-68 note to match.

### The published docs page that describes this behaviour is not in the change list - Severity: Major
- Affected scope: §3.6; README rule 3; the policy trigger "a published docs page"
- Finding: `pustaka/docs/integrations/pr-agents.html` says things this change makes false, and the design does not touch the page:
  - Line 311-313, "send one line and its links… The findings stay on the card; no code is pasted into a chat."
  - Line 334: medium or worse is sent "to a person".
  - Line 348: "one line of text followed by at most three link lines".
  - The routing table at 376-391: the review goes to the author's contact, and the default recipient gets only personless lines "if it wants the kind".
- Recommendation: Add `pr-agents.html` (#whatsapp, #quiet-notices table, #notification-lines, #notification-routing) to §3.6 with the exact sentences that change. Also say whether `changelog.html` is covered by the "wherever v0.87.0 was bumped" rule.

### Text the agent wrote from untrusted PR content now reaches the admin's phone with live links - Severity: Major
- Affected scope: §3.2 step 4; §7 Risks
- Finding: The review body is written by an agent that read a stranger's PR (`prreview.go:147-150`). `screenBody` checks only for credentials. The findings can carry arbitrary URLs and wording planted by the PR author. WhatsApp will make those URLs clickable, and they will arrive from GAOS's trusted sender at the admin-chosen number. D-109 (`decision-log.html:2195`) limits link lines to "a GitHub pull-request URL or GAOS's card link… nothing else". The bell already strips URLs for this reason (`bell_notify.go:73,87`). §7 talks only about private code leaving GAOS, not about a phishing or injection path.
- Recommendation: Decide whether URLs in the findings are removed or defanged (for example, reuse `noticeURL` to strip them). Otherwise state explicitly in §7 and in D-130 that the "nothing else" link rule is relaxed and that the operator accepts it. Add a test for the chosen behaviour.

### The `review:medium` help text becomes wrong and is not updated - Severity: Major
- Affected scope: §3.5
- Finding: Only the `review:high` help text is changed. The `review:medium` entry (`contacts.go:73`) says "The reviewer found a medium problem or worse." After this change a `review:medium` contact never receives high or critical reviews, as §3.5 itself says. The page will tell admins the opposite of what happens. The `notifyOnWants` comment (`contacts.go:304-306`) also stops describing routing for review alerts.
- Recommendation: Change the `review:medium` text too, for example "…a medium problem; high and critical go to the default recipient". Note the `notifyOnWants` comment in the change list. Add an assertion on both help texts.

### Budget arithmetic depends on whether `\n` counts, which is not specified - Severity: Nit
- Affected scope: §3.1 step 6; §3.3 last bullet; §3.2 step 4; test `TestTheLinksSurviveALongAlert`
- Finding: `trimLines` (`wa.go:416-431`) does not count the newlines between lines toward `max`. It also clips the line that overflows rather than dropping it, and trims each line's spaces. If the parser's budget leaves out its own `\n` joins and the newlines inside items, the sent text can exceed 3500 runes, and the test's "≤ 3500 runes" assertion fails. "Drops lines from the end" also misdescribes `trimLines`.
- Recommendation: State that the budget counts every rune including `\n`, inside items and between them. Correct the description of `trimLines`.

### Two anchors are off by a few lines - Severity: Nit
- Affected scope: §3.4 "When this fires"; §3.2 step 4
- Finding: The sweep's `LabelPRReviewNeedsManual` skip is at `prreview.go:512`, not 516. `Notify`'s `text+" · card "+t.ID+n.cardLines(t)` is at `notify.go:274`, not 272.
- Recommendation: Correct both references.

### The test table describes two existing tests wrongly - Severity: Nit
- Affected scope: §4
- Finding:
  - `TestAHighFindingIsPostedAndHandedToAPerson` (`prreview_test.go:126-134`) sets no `notify` and checks no notification, so "the notification it checks moves from `notify` to `alert`" has nothing to move.
  - `TestAReviewFindingReachesThePullRequestAuthorsContact` is labelled "(medium)", but it calls `Notify` with `review:high` (`notify_test.go:47`).
  - `TestReviewAlertFindings` tests a `prreview.go` function but is placed in `notify_test.go`.
- Recommendation: Say what the edit to `TestAHighFindingIsPostedAndHandedToAPerson` actually adds (a new assertion that `alert` is called once), fix the "(medium)" label, and put the parser test beside the parser.

### The `tracker` destination on `*` is unreachable - Severity: Nit
- Affected scope: §3.2 step 3; the `…GoesToTheGroup` test row
- Finding: `ValidContact` refuses `*` with destination `tracker` (`contacts.go:170-171`), and `contactBook` drops invalid contacts (`notify.go:196`, `contacts.go:226`). The branch "a `tracker` destination therefore resolves to `""`" can never happen, and the test case "one with destination `tracker`" probably cannot be built through the store.
- Recommendation: Note that the case is refused at save, keep the `destFor` call only for the invalid-stored-value guard, and drop or rephrase that test case.

### "Never contains a credential" overstates what the detectors guarantee - Severity: Nit
- Affected scope: §3.1 last paragraph
- Finding: `screenBody` only reports whether the detectors fired. D-128 itself acknowledges "a secret the detectors miss".
- Recommendation: Say "the result has passed the same egress detectors as the GitHub post".

### §1's routing description blurs the tracker step - Severity: Nit
- Affected scope: §1, paragraph 2
- Finding: Two corrections:
  - The tracker step applies only when no contact exists at all (`notify.go:62-71`). A contact that filters the kind out sends the line to the group, not to the tracker.
  - `notifyOnWants` is not consulted inside `resolveDestination`'s caller the way the sentence implies. It is applied in `resolveDestination` at `contacts.go:333`.
- Recommendation: Reorder the sentence: contact if it wants the kind; no contact at all → tracker; otherwise → group.

### Project terms and steps assumed without definition - Severity: Nit
- Affected scope: Throughout; §3.6 last-but-one bullet
- Finding:
  - "the group" (the pinned WhatsApp group, `wa.go:68`), "tracker number", "GAOS marker" and "the live hook" are not defined or linked.
  - "Wherever v0.87.0 was bumped in commit `2c10751`" makes the reader dig through git to learn which files change.
- Recommendation: Add a short glossary or inline links, and list the version-bearing files explicitly.

Counts: B=0 M=6 N=7
