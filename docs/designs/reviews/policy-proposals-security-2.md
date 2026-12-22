# Security review: policy-proposals, revision 2

## What this proposes

- **Sorting.** On a repository with a coding policy catalog, GAOS sorts each reviewer finding before posting. Only findings that cite a catalog policy reach the pull request.
- **Gaps.** An uncovered high or critical finding is kept off the pull request and stored as a `PolicyProposal`. A model-text-free message goes to the product's default recipient, else the group.
- **Everything else uncovered.** Medium and low findings are only counted in the log. A `[PROMPT-INJECTION]` finding is removed, the card is held and a message is sent.
- **Decisions.** Auto-fix admins approve, add, dismiss or reopen proposals on a new back-office page. Admin-confirmed labels of approved proposals go into later reviewer packets as "known gaps".
- **Agents' pull requests.** A gap also holds the card, and the hidden review marker carries the gap's severity so the revision loop stops.

## How the existing system works, per this document

- A reviewer agent reads an untrusted pull request and returns one review block. GAOS parses it, screens it for secrets, checks citation shape and link host, and posts it.
- GAOS does not check that a cited id exists. `[GENERAL]` is allowed at any severity and counts towards requesting changes, holding the card and alerting.
- High and critical reviews hold the card for a person. Agents' pull requests enter a revision loop that a high or critical marker stops.
- Admin changes need a session, an auto-fix admin account and a non-replay view. The gate enforces same origin and the read-only role.

## Trust boundaries checked

| Boundary | Result |
|---|---|
| Browser to dashboard | Sound. The gate verifies a real session, refuses cross-origin writes and refuses read-only accounts (`dashboard/auth.go:664-690`). The new routes reuse the admin check (`dashboard/handlers_aiprofiles.go:20`). "Only an admin decides" can be implemented. |
| Untrusted diff to reviewer to GAOS | Most findings below are here. |
| GAOS to the forge | SEC-1, SEC-4 and SEC-9. |
| GAOS to WhatsApp | The text carries no model output, which is right. Volume is unbounded (SEC-5). |
| Store to later reviewer packets | Limited to approved labels, screened twice. One residual (SEC-8). |
| New external origin or credential | None. |

## Findings

### SEC-1 A detected prompt injection stops blocking the pull request and is posted as a clean review - Severity: High
- Component: review sorting and posting
- Evidence: `docs/designs/policy-proposals.md:36`, `:91-92`, `:113-115`; today's behaviour at `dashboard/prreview.go:315`, `:769-771`
- Attack path:
  - A pull request author plants text that instructs the reviewer, and the reviewer notices it. Today that is a high finding, so on a configured product with a known, different author GAOS requests changes.
  - Under the design the finding is removed, the severity is recomputed from what is left, and GAOS posts a comment. With nothing left it reads "No coding policy violation found."
  - The other conclusions of a reviewer known to have been targeted are also posted as trustworthy. Nothing on the forge slows the merge.
  - The recorded operator choice (`:40`, `:233`) covers gaps, not injection. I rate this High rather than Medium because an existing control is removed at the moment an attack is detected.
- Remediation: On `Injection`, post nothing and hold the card before the post, as `holdSecret` does. Alternatively, post a fixed neutral sentence ("a person must review this pull request") that keeps the request for changes. Never post the "no violation" sentence. Also hold on a closed pull request, which `:115` currently excludes.
- Effort: small

### SEC-2 A merge silently clears the new holds - Severity: Medium
- Component: card holds
- Evidence: `docs/designs/policy-proposals.md:38`, `:115` (no hold reason is specified); `dashboard/prflow.go:1039-1051`, `:1058-1077`
- Attack path:
  - `finishMergedReviewLocked` moves every held reviewer card to DONE once its pull request is merged. Only the reason `secret-held` is exempt.
  - An injection hold, or a hold because a critical gap could not be recorded, therefore disappears at the merge. The pull request page gives the merger no reason to wait.
  - For a merged pull request whose recording failed, the next poll clears the hold the design has just set.
  - I rate this Medium because the message has already been sent and the conversation survives until it is pruned.
- Remediation: Define named reasons for the injection hold and the unrecorded-gap hold. Exempt both in `finishMergedReviewLocked`, keep `reviewPosted` correct for them, and add a test that merges while each hold is set.
- Effort: small

### SEC-3 A serious gap can end with no record, no hold and no message - Severity: Medium
- Component: recording order
- Evidence: `docs/designs/policy-proposals.md:38` against `:112`, `:114`; `dashboard/prreview.go:737-741`, `:814-825`; `dashboard/reviewnow.go:461-473`
- Attack path:
  - The design says a gap always ends in a stored occurrence or a held card. Step 6 records nothing when the review is refused or the post fails, and the card becomes FAILED with no message.
  - One covered finding without a code example is enough to discard a critical gap in the same reply. A steered reviewer can cause that.
  - The claim that a restart writes the findings anew is not always true. If a post landed but its response was lost, *Review now* finds it, holds the card as "already posted" and never runs again. The gap is then never recorded.
- Remediation: When a reply with a gap is refused or its post fails, record the gaps or send the message. `Key` covers a second delivery of the same reply, and a rewritten finding is a tolerable duplicate. In the "found on the forge" path, process the stored reply's gaps. Otherwise correct the guarantee at `:38`.
- Effort: small

### SEC-4 The hidden marker publishes that an undisclosed serious flaw exists - Severity: Medium
- Component: review marker on agents' pull requests
- Evidence: `docs/designs/policy-proposals.md:113`, `:187`; `dashboard/prrevision.go:87`, `:93-95`, `:524`
- Attack path:
  - The marker is an HTML comment with a plain `sev=` value. Anyone who can read the pull request can read it in the comment source or through the API.
  - A body that says "no violation" with `sev=critical` tells that reader GAOS found an unfixed critical problem and has not disclosed it. The diff narrows the search. This matters most on a public repository.
  - It contradicts "never shown on the pull request" in BR-80.
- Remediation: Do not put the gap's severity in the marker. `sev=none` already keeps a GAOS review out of the revision candidates (`:524`), and the held card stops later rounds (`dashboard/prrevision.go:724-737`). Close the short window between post and hold with state inside GAOS.
- Effort: small

### SEC-5 One review can flood the messages and exhaust the proposal cap - Severity: Medium
- Component: `RecordPolicyGaps` and `NotifyPolicyGap`
- Evidence: `docs/designs/policy-proposals.md:89` ("all of them"), `:143`, `:157`; `dashboard/prreview.go:26`; compare the 30-comment bound at `dashboard/prinline.go:15`
- Attack path:
  - A review body may hold 16,000 bytes and a minimal finding needs a few dozen. A steered or faulty reviewer can return hundreds of `[GENERAL]` high findings with different titles.
  - Each creates a proposal and a message, because the limit is per proposal and pull request.
  - At 200 open proposals, every later review of that product with a new gap is held until an admin dismisses rows one at a time. Real alerts are buried in the same burst.
- Remediation: Cap new proposals per review, for example at 10. Above that, hold the card and send one message. Send one message per review that lists the ids. Add a bulk dismiss, or a cap per pull request.
- Effort: small

### SEC-6 A different serious bug can be absorbed into an existing proposal and its text lost - Severity: Medium
- Component: occurrence storage
- Evidence: `docs/designs/policy-proposals.md:125`, `:129`, `:141-142`, `:155`, `:168`
- Attack path:
  - A finding that cites `[PP-3]`, or repeats a title, becomes "one more occurrence" whatever the bug really is. This includes dismissed proposals.
  - The row keeps only the first finding's text. The occurrence stores `head`, which could mean the finding's head or the commit; the document does not say.
  - The recipient reads "seen again" and opens a page describing another bug. *For the developer* also copies the first occurrence.
  - A vague title, or a steered reviewer that cites a known id, can therefore hide a new critical flaw. Its text survives only in the conversation, until that is pruned.
- Remediation: Store each occurrence's own severity and finding text, cut and screened. Show it on the page and build *For the developer* from the chosen occurrence. Rename `head` to say which meaning is intended. Word the message for a dismissed match so that it asks for a check.
- Effort: small

### SEC-7 Untrusted and sensitive text is kept for ever with no way to remove it - Severity: Medium
- Component: retention
- Evidence: `docs/designs/policy-proposals.md:123`, `:125`, `:172`, `:246`; BR-41 at `pustaka/docs/product/brd.html:1305`
- Attack path:
  - The detectors are pattern-based. A credential they miss is copied from the reply into `finding` or `example`, which no action can edit, redact or delete.
  - Pruning the conversation, today's remedy, leaves this copy. The prune certificate would then be incomplete.
  - The page also gathers unfixed high and critical flaws of every product in one list, readable by every signed-in account, including read-only ones. That is easier to harvest than individual card conversations.
- Remediation: Add an admin *redact* action that empties the text fields and occurrence text, keeps the id and status, and emits the event. State how pruning treats proposals. Consider limiting finding and example text to accounts with write access, or record the operator's acceptance.
- Effort: small

### SEC-8 One-click confirmation can pass a model-written title into later packets - Severity: Low
- Component: approval label
- Evidence: `docs/designs/policy-proposals.md:65`, `:149`, `:241`
- Attack path: The label is "typed or confirmed". If the form is pre-filled with the title, text derived from an untrusted diff reaches every later review of that product after one click. The format check allows a short instruction or an over-broad phrase, which is the risk `:65` describes.
- Remediation: Leave the label field empty and show the title beside it as text. State on the form that later reviewers read the label.
- Effort: quick-win

### SEC-9 Some uncovered text still passes the sorting - Severity: Low
- Component: `sortReview` and catalog loss
- Evidence: `docs/designs/policy-proposals.md:82`, `:86`, `:91`, `:109-112`, `:187`; `dashboard/prreview.go:735-743`
- Attack path:
  - A finding with no citation is "kept" because the validator refuses it. The validator does not run when the severity is `none` or the cached context is lost, so the finding is posted.
  - Prose that is not a numbered item is also kept when nothing else is removed.
  - With a lost context and an unreachable portal, an invented policy id is posted. BR-80 as written promises none of this can happen.
- Remediation: When a catalog kind applies, treat an uncited finding as uncovered if the validator will not run. For severity `none`, post the fixed sentence. Hold the card when the catalog cannot be read after a lost context, or state the exception in BR-80.
- Effort: small

### SEC-10 The policy draft can carry active HTML into the documentation portal - Severity: Low
- Component: *Policy draft* text area
- Evidence: `docs/designs/policy-proposals.md:94`, `:167`, `:172`
- Attack path: The page shows the draft safely as text, but the draft is made to be pasted into a published Markdown site. Raw HTML, links or HTML comments written by a model that read an untrusted diff may become active there. An HTML comment is also invisible on the rendered page. Whether the portal removes HTML cannot be verified from this repository.
- Remediation: Escape `<`, `>` and `&` in the prose parts of the draft and make URLs in them inert. Name HTML and links in the warning above it.
- Effort: quick-win

### SEC-11 The product that owns a proposal is not stated where it is recorded - Severity: Low
- Component: product scoping
- Evidence: `docs/designs/policy-proposals.md:58`, `:114`, `:138`, `:157`; `dashboard/prflow.go:937-947`
- Attack path: Known gaps are read from the first product that owns the repository. The document does not say whether recording and messaging use that product or the card's own. If two products list one repository, a serious finding could be filed under, and announced to, the wrong product. A valid `[PP-n]` could also be treated as foreign.
- Remediation: State that the card's product (`t.DeskID`) is used for the known gaps, the recording and the message. Add a test with a shared repository.
- Effort: quick-win

## Accepted risks, not counted

- The developer is not told of a gap, and a gap does not block a human's pull request. The document records both as the operator's choice (`:40`, `:233`, `:238`).
- Uncovered medium and low findings, including authorisation and injection ones, leave only a log count (`:35`, `:239`).

The one High finding, SEC-1, blocks "Approved" under `docs/rules/gaos-design-review.md:101-102` until it is resolved.

Counts: Critical=0 High=1 Medium=6 Low=4
