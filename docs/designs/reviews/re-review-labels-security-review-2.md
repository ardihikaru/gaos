# Security review: re-review-labels (revision 2)

I reviewed `docs/designs/re-review-labels.md`. Below, "design" means that file. Other paths are relative to ``.

## What this proposes

- **Trigger:** a developer adds `#1-re-review` or `#2-re-review` on GitHub to ask for a second or third AI review. GAOS learns this from a Brain Town event or its own poll.
- **Gate:** GAOS checks the source of the pull request, that there is a new commit, and that the account that added the label has write permission. It then plans one card per round.
- **Input:** the re-review packet also carries GAOS's earlier blocking reviews.
- **Clearing:** GAOS writes a hidden `gaos-clear` mark in the posted review and dismisses its own "Request changes" reviews. This happens only if:
  - the result is below medium;
  - the diff was whole and unmoved;
  - the earlier blocks were in the packet in full.
- **Labels and pages:** GAOS also writes four descriptive labels. The board and the Pull requests page gain a filter and a legend.

## How the existing system works, per this document

- GAOS reviews a pull request once, with a "review token". A medium or worse finding posts "Request changes", which stays until a maintainer dismisses it.
- Reviews end in a hidden marker with a hash of the card id and the severity. GAOS recognises its own reviews by login plus marker, and strips marker shapes from model text.
- High and critical reviews leave the card in Review for a person.
- A separate revision loop, off by default, handles agent pull requests.
- The poll reads open rows every 5 minutes, then hourly.

## Trust boundaries touched

| From → To | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| GitHub label → GAOS | GitHub's `labeled` event names the account | write, maintain or admin permission (design:81) | closed label list, pull request re-read | wait or refuse; see SEC-6 |
| Diff and earlier reviews → model | none, untrusted data | — | egress pass, "untrusted" heading | no clear mark |
| Model reply → dismissal | none | `reviewClears` and the clear mark | see SEC-1, SEC-2, SEC-3 | fails open on omission |
| GitHub review text → GAOS | login plus marker | — | text itself is not verified (SEC-2) | — |
| GAOS → GitHub (label, dismiss) | review token | the bot's Write role | own, marked, standing reviews only | told once, not retried |
| Browser → back office | verified session (`dashboard/auth.go:417`) | auto-fix admin list for starts (`dashboard/reviewnow.go:175`) | GET filter values, unknown ones dropped | — |

**Checked, no finding:**
- The back-office restart path has a real identity check, so "only an auto-fix admin" can be implemented.
- The event is only a hint and the pull request is read again.
- Other label names are neither stored nor logged.
- Dismissal is limited to GAOS's own marked reviews.
- `stripMarkers` already removes the `gaos-clear` shape from model text.
- The design adds no event type, so BR-05 holds.

## Findings

### SEC-1 The block is lifted because the model said nothing, not because it confirmed the fix - Severity: High
- Component: clear decision (contract and `reviewClears`)
- Evidence: design:120 (the model must "not list points that were fixed"); design:146-153; design:238 (risk accepted as "Cannot be detected"); design:239 (advises adding the account to the branch rule's dismissal list)
- Attack path: The pull request author controls the diff the model reads. If the model skips an earlier point, through steering or plain omission, the reply looks the same as "fixed". GAOS then dismisses the block. On a branch that restricts who may dismiss, a developer without that right gets the dismissal through GAOS's account. I was torn between Medium and High; I chose High because this is the main control on a privileged action and it fails open.
- Remediation: Give each standing blocking point an id in `previous-review.md`. Require a machine-readable answer per id: fixed or open, with a place in today's diff. Write the clear mark only when every id is answered "fixed"; a missing, unknown or duplicate id gives no mark. Do not post the list if it adds noise. This does not stop a model that lies, so keep the design:238 risk for that case only.
- Effort: small

### SEC-2 Clearing trusts review text that other people can edit - Severity: High
- Component: `previous-review.md`, `Seen`, the clear mark
- Evidence: design:114-116 (standing blocks are read back from GitHub and count as seen when "whole"); design:139-146; design:163 (`clearBlocks` rechecks state, severity, commit and base, but not `Whole`, `Seen` or `reviewClears`); design:231; design:241 (the design accepts that a write user can edit GAOS's review)
- Attack path:
  - **Edited block:** A write-access account edits GAOS's round 1 block and deletes or softens the findings, leaving the marker. The edited text is "whole", so `Seen` passes and the model never sees the original points. GAOS then dismisses the block. Injected text would also appear under "Your previous reviews".
  - **Planted mark:** The mark can be planted between the post and the clearing step, or during a restart. The rechecks at design:163 do not cover the three conditions above, so the answer at design:241 is incomplete.
- Remediation:
  - Build the earlier points from GAOS's own record: the stored reply of the card, or a digest of each posted body and inline comment saved at post time.
  - If the GitHub text differs from that record, or the record was pruned, write no clear mark and tell a person.
  - Take the clear decision and review ids from GAOS's store. Treat the mark on GitHub as a crash hint that must match it.
- Effort: small

### SEC-3 `reviewClears` accepts an untagged finding when the headline is `low` - Severity: Medium
- Component: `reviewClears`
- Evidence: design:150-153 (`saysFinding` applies only to `none`; with `low` only numbered items are checked); `dashboard/prinline.go:75` (only numbered lines become items); `dashboard/prreview.go:886` (the check that findings exist runs only with a catalog)
- Attack path: In a repository without a catalog, a model answers `low` and describes a still-open serious problem as a bullet or a paragraph with no severity tag. There are no numbered items, so the "every numbered item" test passes on an empty list. The block is dismissed while the posted review describes the problem.
- Remediation: For `low`, require at least one numbered item. Refuse when the preamble or any text outside the items has a file and line, a citation or a severity tag. Add both cases to test 15.
- Effort: quick-win

### SEC-4 Nothing reacts to commits pushed after a dismissal - Severity: Medium
- Component: clearing, and the poll
- Evidence: design:164 (only a head that moved during the dismissal is told); design:237 (risk accepted "as with any approval on GitHub")
- Attack path: A developer pushes a fix, gets the block dismissed, then pushes the bad code back. No block stands, no review runs, and nobody is told. Before this change the block survived every push until a person acted. The comparison with approvals is also weak: a branch rule can drop stale approvals on a push, but nothing restores a dismissed block.
- Remediation: Store the cleared commit on the row. When the poll sees another head on an open pull request, tell the default recipient once and show "new commits since the block was dismissed". Make the required human review a condition for allowing dismissal, not only advice in the guide.
- Effort: small

### SEC-5 A label closes the "a person must act" hold before the new review has run - Severity: Medium
- Component: `PlanRequestedReview`, row 9
- Evidence: design:98 and design:101 (a posted high or critical card moves to Done when the next round is planned); design:102-103 (a failed or canceled round is used up); `dashboard/prreview.go:991-995` (the hold exists so that a person takes over)
- Attack path: The author of a pull request with a critical finding pushes any commit and adds the label. The operator's hold goes to Done at once. If round 2 then fails or is canceled, the critical finding no longer waits for anybody. Where the first review was only a comment (an unconfigured product, an agent's pull request, or an unknown author), no GitHub block remains either.
- Remediation: Keep the old card in Review until the new round is posted, and finish it in that step. Leave the pair out of the cap count so the swap still adds none. If the new round fails or is canceled, the old hold stays.
- Effort: small

### SEC-6 The asker check can be blocked by an account with less permission - Severity: Low
- Component: `reReview`, step 5
- Evidence: design:81 (only the newest `labeled` event counts; more than 5 pages is refused; the answer is kept until a push); design:145 and design:160 (an incomplete event list also stops clearing)
- Attack path: A triage account can add the label first, or remove and re-add it. GAOS refuses and remembers that for the head, so a later valid request by a developer is ignored until a new push. An account that can create many issue events can pass the 500 limit and block both rounds and clearing. Both cases fail closed, so this is denial of service only.
- Remediation: Key the remembered answer by the id of the `labeled` event, not only by the head. Do not remember failed reads. Read the last pages first to find the event. Say in the waiting title which reason applies.
- Effort: quick-win

### SEC-7 GAOS's own account can write a trigger label and passes the asker check - Severity: Low
- Component: `addAILabels`, and step 5
- Evidence: design:60 (it refuses only names outside the list, and the list includes both re-review labels); design:81; design:12 (says the fix token is another account); `pustaka/docs/integrations/github-bot-account.html:151` (one bot account holds both tokens)
- Attack path: A later caller or a bug could make GAOS add `#1-re-review`. Its account has Write, so the check passes and GAOS requests its own paid review and possible dismissal. No caller does this today.
- Remediation: Let `addAILabels` accept only labels whose "Added by" is GAOS. Refuse an asker that is the review or fix account. Correct the definition at design:12.
- Effort: quick-win

### SEC-8 A GitHub login is recorded in the same form as a back-office account - Severity: Low
- Component: audit trail
- Evidence: design:82 (`actorAlias` of the GitHub account); `dashboard/prflow.go:751-757` (the alias is the local part of a signed-in account's address)
- Attack path: A GitHub login equal to an operator's alias makes the event history read as if the operator asked for the round and closed the held card.
- Remediation: Record the origin with the name, for example a `github:` prefix, in both payloads. Add a test with a login that equals an operator's alias.
- Effort: quick-win

## Limits of this review

- I read the design and source only and ran nothing. GitHub's behaviour on editing reviews and restricting dismissals is from general knowledge and the design's own statements (design:239, design:241).
- I did not open Brain Town's code, so `pr.labeled` is unverified.
- SEC-1 and SEC-2 are High, so under `docs/rules/gaos-design-review.md` the design cannot move to Approved while they are open.

Counts: Critical=0 High=2 Medium=3 Low=3
