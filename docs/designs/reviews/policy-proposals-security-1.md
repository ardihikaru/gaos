# Security review: `docs/designs/policy-proposals.md` (revision 1)

## Paraphrase

**What this proposes**

- When a reviewer card had a coding-policy catalog, GAOS sorts the model's findings by their first bracketed citation.
- Findings citing a catalog policy are posted as today. All others are removed from the pull request.
- Removed high and critical findings become `PolicyProposal` rows, or one more occurrence of an existing row, with a notice only when the row is new. Removed medium and low findings are only counted in a log.
- An auto-fix admin approves, adds, dismisses or reopens a proposal on a new global page.
- Titles of approved and dismissed proposals go into later reviewer packets, so a reviewer can cite `[PP-n]`.

**How the existing system works, per this document**

- The reviewer replies with a severity and numbered findings. GAOS screens the body for secrets and checks the form of the policy evidence, but not whether the policy id exists.
- GAOS then posts the review. Depending on severity it also requests changes, holds the card and alerts a person, or plans a review defect.
- `[GENERAL]` findings currently count in all of that.
- Back-office writes pass the session, same-origin and read-only gate, then the auto-fix admin list.

Both sections can be paraphrased, so there is no comprehension finding.

## Trust boundaries touched

| Boundary | Authenticated by | Authorised by | Validated by | If the far side fails |
|---|---|---|---|---|
| Pull request to reviewer to `afterRun` | Forge token; the text itself is untrusted | Nothing; the sorting now decides what is suppressed | Whole-body `screenBody`, then a citation regexp (SEC-1, SEC-6) | A failed gap write is only logged (SEC-5) |
| Stored proposal to later packet | GAOS itself | An admin's approve **or dismiss** (SEC-3) | Egress pass on the packet | The packet is refused (SEC-6) |
| GAOS to WhatsApp | Gateway credential | Contact routing (SEC-4) | Bell text is screened; the WhatsApp line is not | Failure recorded, not retried later |
| Browser to `/proposals` | Session, `dashboard/auth.go:668-691` | `autoFixAdmin` for writes | 32 KiB cap, same-origin check, `screenBody`, `html/template` | 4xx |
| Dashboard to ArcadeDB | Database user | Existing grants | Bound parameters, per the `AiProfile` pattern | `mutate` retry |

The rubric says the back office authenticates nobody. That is out of date for this base: the gate requires a session and refuses writes from read-only accounts. The design's admin rule can therefore be implemented.

I found no injection, CSRF, IDOR or path-traversal weakness in the two proposed routes as specified.

## Findings

### SEC-1 A file name in the pull request can decide the sorting and suppress a covered finding - Severity: High
- Component: `splitUncovered`, citation and severity extraction
- Evidence:
  - `docs/designs/policy-proposals.md:8-9` and `:69-79`: the citation is the first match anywhere in the finding, and the severity is the first tag before the reason.
  - `dashboard/prreview.go:325` and `:367`: neither regexp is anchored.
  - `dashboard/prinline.go:32`: the anchor path may contain brackets and parentheses.
  - `docs/designs/policy-proposals.md:220-221`: the design claims this "opens no new door".
- Attack path:
  - The contract puts `path:line` before the policy id, and the pull request's author chooses the path.
  - A directory name shaped like a general or unknown citation is matched first, so a correctly cited finding is treated as uncovered and removed.
  - A directory name shaped like a low severity tag lowers the finding's severity, so it is dropped with only a log count.
  - When another finding is removed, the same tag lowers `kept.Severity`. That can avoid the change request, the hold and the alert.
  - This needs no influence over the model, so it is a new door. Bracketed and parenthesised directories are also ordinary in some frontend frameworks, so it can happen by accident.
- Remediation:
  - Parse the anchor with `itemAnchor` first. Read the citation only from the bracket immediately after it, and the severity only from the text after the anchor, outside code fences and inline code.
  - If the citation is missing from that position or ambiguous, keep the finding. If any `known` id is cited in the header, treat the finding as covered.
  - Never let a recomputed severity fall below the review's own unless every kept finding has an unambiguous tag.
  - Add tests with brackets and parentheses in paths, and correct §10.
- Effort: small

### SEC-2 A critical uncovered finding no longer holds the card, and a repeat reaches nobody - Severity: High
- Component: `afterRun` control flow, `RecordPolicyGaps`
- Evidence:
  - `docs/designs/policy-proposals.md:92`: everything after the sorting works on `kept`.
  - `:123-124`: a cited or same-title gap sends no notice, "whatever its status".
  - `:196`: TC-1306 asserts no hold and no alert.
  - `dashboard/prreview.go:829-836`: today's hold and alert.
  - `dashboard/prreview.go:314-315` and `:914`: the contract requires reporting injection attempts as high, and always checking authorisation, injection and secrets.
  - `pustaka/docs/product/brd.html:1317` (BR-69): a high or critical GAOS review hands an agent's pull request to a person.
- Attack path:
  - A critical authorisation flaw with no matching policy is reported as `none` or as the severity of a lesser finding. The card finishes and the pull request looks clean.
  - If the gap matches an existing proposal, including a dismissed one, there is no notice either. A second, different pull request with the same class of flaw passes silently.
  - The reviewer's own report of a prompt-injection attempt has no policy, so it is removed the same way.
  - On an agent's pull request the revision loop sees no high marker and continues, which defeats BR-69.
  - The operator accepted that the developer is not told. §10 relies on the notice and the open count, and neither covers a repeat.
- Remediation:
  - Keep the finding off the pull request, but compute the internal outcome from the original review. A high or critical gap should still hold the card and alert the default recipient.
  - Send a notice for every new pull request that hits a gap, whatever the proposal's status.
  - Exempt reports of injection attempts from the sorting.
  - State how BR-69 is kept without exposing the finding.
- Effort: small

### SEC-3 Dismissing a hostile title still feeds it to every later reviewer - Severity: High
- Component: known-gaps packet part
- Evidence:
  - `docs/designs/policy-proposals.md:57-60`: `approved` **or `dismissed`** titles are included. An open title is excluded because it could teach reviewers to hide violations.
  - `:52`: citing `[PP-n]` waives the three proposal lines.
  - `:123`: any same-product id is accepted, whatever its status.
  - `:132-137`: no action lets the admin edit the title.
- Attack path:
  - A pull request steers the reviewer into proposing an over-broad title. The admin rejects it with the natural action, dismiss, and that places it in later packets for the product and kind.
  - Later reviewers are told to cite it instead of a policy. Those findings are removed, and under SEC-2 no notice is sent.
  - One pull request can thus weaken reviews of many others. The statement that the part is data does not help, because the contract tells the model to act on it.
- Remediation:
  - Include only approved proposals, under a short label the admin types or explicitly confirms. Never use the model's title.
  - Normalise the label to one line and strip control characters, backticks and brackets.
  - Accept `[PP-n]` only when that id was in this card's packet and its kind matches. Otherwise treat it as `[GENERAL]`.
  - Keep the three lines mandatory so a person can check the match.
- Effort: small

### SEC-4 The notice is routed to the last committer, usually the author - Severity: High
- Component: `policy:proposal` notice
- Evidence:
  - `docs/designs/policy-proposals.md:141-142`: the notice reaches the group and "never the pull request's author".
  - `dashboard/main.go:661`: `notify` is `nt.Notify`.
  - `dashboard/notify.go:179-188`: kinds outside `review:`, `pr:` and `automation:` resolve to `pullCommitAuthors`, first entry.
  - `dashboard/github.go:261-279`: that list is last commit first.
  - `dashboard/contacts.go:336-338`: a contact with no opt-ins receives everything.
  - `dashboard/notify.go:72-91`: a login with no contact falls through to the tracker number.
- Attack path:
  - The person who pushed the last commit receives the title of an undisclosed high or critical flaw. The group does not, because the line has one destination.
  - The main mitigation in §10 therefore goes to the wrong person, who may be the one who introduced the flaw. Only the bell remains for the operator.
- Remediation:
  - Add an explicit route for `policy:proposal` to the default recipient, else the group, that never calls `whoFor` or `viaTracker`.
  - Test it with an author who has a contact, one with only a tracker person, and one with neither.
  - Amend BR-68, which defines who receives each line.
- Effort: quick-win

### SEC-5 Caps and storage failures discard critical findings with only a log line - Severity: High
- Component: `splitUncovered` limits, `RecordPolicyGaps`
- Evidence:
  - `docs/designs/policy-proposals.md:78-79`: at most five gaps per review, in body order, and a sixth only counts in `dropped`.
  - `:91`: a recording failure is logged and the review continues.
  - `:126`: at 200 open proposals a new one is refused and logged.
- Attack path:
  - A noisy or steered review places five lesser gaps before the critical one, which is lost.
  - Repeated distinct titles fill the instance-wide cap of 200, after which every product loses new gaps.
  - A database failure has the same effect. The review is posted and the card resolved, so the boot sweep never retries.
  - The finding is already hidden from the pull request, so nobody is told in any of these cases.
- Remediation:
  - Rank gaps by severity before cutting.
  - Make the open cap per product, and send a notice when it is reached.
  - On overflow, refusal or storage failure, hold the card for a person with a fixed reason. Do not finish it as clean.
- Effort: small

### SEC-6 Extracted fields are not screened again before they are stored - Severity: Medium
- Component: gap extraction and storage
- Evidence:
  - `docs/designs/policy-proposals.md:87`: only the whole reply body is screened. `:222` relies on that.
  - `dashboard/egress.go:363-364`: the assignment detector is anchored to the start of a line.
  - `dashboard/prreview.go:686-703` and `dashboard/prinline_test.go:257-271`: the inline split already screens its pieces again for this reason.
- Attack path:
  - Removing a label or an anchor moves text to the start of a line, so a value the whole-body screen missed becomes detectable only afterwards.
  - It is then stored and shown to every signed-in account, including in the copyable text areas.
  - If a title that trips a detector reaches the known-gaps part, the egress pass refuses every later review packet that carries it. That stops reviews for the product.
- Remediation:
  - Run `screenBody` on each extracted field and on the rendered draft and developer texts before storing. On a match, store nothing and use the existing secret hold.
  - Screen each title again when building the packet part, and leave out a match as `screenPolicies` does.
  - Screen each manual form field separately.
- Effort: quick-win

### SEC-7 The WhatsApp notice carries a model-written title without defanging - Severity: Medium
- Component: `policy:proposal` notice text
- Evidence:
  - `docs/designs/policy-proposals.md:141`: the title is in the notice text.
  - `dashboard/notify.go:274-288`: `Notify` sends that text as given.
  - `dashboard/bell_notify.go:77-97`: only the bell copy is cleaned and screened.
  - `dashboard/notify.go:407-428`: review alerts are defanged and quoted for this reason (D-130).
- Attack path: a pull request steers the title into a link or a phrase that looks like a GAOS instruction. It arrives as a clickable line from GAOS's trusted sender.
- Remediation: send only the id, severity and card link on WhatsApp, with the title on the page. If the title must be sent, screen it and pass it through `alertSafeText` on its own quoted line.
- Effort: quick-win

### SEC-8 The policy draft can carry untrusted text into the authoritative catalog - Severity: Medium
- Component: policy draft text area
- Evidence:
  - `docs/designs/policy-proposals.md:139` and `:153-156`: a copyable draft is built from model text, and the operator adds it to the policy repository by hand.
  - `dashboard/codingpolicy.go:469-473`: the catalog is presented to reviewers as the authoritative reference.
- Attack path: a hostile rule or example, possibly with invisible characters or an unbalanced fence, is copied into the catalog. It then instructs every later reviewer. The admin's reading is the only control, and the design does not say the draft is untrusted.
- Remediation:
  - Drop control, zero-width and bidirectional characters, and balance or neutralise fences.
  - Put a visible warning beside the draft that a model wrote it from an untrusted pull request.
  - Leave the rule as `TODO` until the admin fills or confirms it.
- Effort: quick-win

### SEC-9 The list of unfixed flaws is readable by every account, and the design does not say so - Severity: Low
- Component: `proposals` view
- Evidence:
  - `docs/designs/policy-proposals.md:146-155` and `:163-164`: any signed-in person reads the global page.
  - `dashboard/auth.go:687`: read-only accounts are limited on writes, not reads.
- Attack path: a read-only account gets one cross-product index of high and critical flaws, with paths, lines and examples, that were deliberately kept off the pull requests. The text is already readable card by card, so this is aggregation, not new access.
- Remediation: record the decision. Prefer showing the finding, example and occurrences only to auto-fix admins, and set `no-store` on the view as other sensitive views do.
- Effort: quick-win

## Severity notes

- SEC-2 to SEC-5 were torn between Medium and High. I chose High because the design removes the finding from the pull request, so the internal path is the only remaining control.
- SEC-1 was torn between High and Critical. I kept High because GAOS's review is one input to a merge that a person still decides.

Under `docs/rules/gaos-design-review.md:101-102`, the open High findings block the move to Approved.

This was a static review. I ran nothing and opened no credential-bearing file. The operator's backtest figures at `docs/designs/policy-proposals.md:20-21` cannot be verified from the repository, as the design itself says.

Counts: Critical=0 High=5 Medium=3 Low=1
