# Security review: `docs/designs/pr-review-inline.md`, round 1

## What this proposes

- The reviewer's packet carries more of each coding policy: longer rules, scope and detection cue, still within 48 KiB.
- Findings that name a line in the diff are posted as GitHub inline comments, at most 30, with a summary body. If GitHub answers 422, GAOS falls back once to a single body.
- Two new back-office POST routes, for auto-fix admins only:
  - one starts a review from a pasted pull request reference;
  - one plans another round for a pull request already reviewed, closing a held card as "superseded".
- A `review-backtest` subcommand replays saved pull request cases through the production prompt and parser. With `-send`, it sends them to the AI gateway.

## How the existing system works, per this document

- GAOS plans one reviewer card per pull request and gives the agent the diff and the policy catalog.
- It parses and screens the reply, checks the policy evidence, and posts one body pinned to the reviewed commit.
- A high or critical finding leaves the card in `REVIEW` with `pr-review:needs-manual`.
- *Review now* works only for a pull request that has a row and no card.
- Later rounds exist only for agents' pull requests.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | On failure |
|---|---|---|---|---|
| Browser to dashboard | A real session, checked by the gate (`dashboard/auth.go:668-685`) | `autoFixAdmin` (`dashboard/handlers_autofix.go:18`) | Origin check for non-GET (`dashboard/auth.go:664`), `parsePRLink` | Refusal. Gaps: SEC-1, SEC-6, SEC-7 |
| Dashboard to forge | Review token | Product ownership of the repository | `screenBody`, before the split | One-body fallback. Gaps: SEC-3, SEC-4, SEC-8 |
| Command line to gateway | Gateway credentials | Nothing in the design | `Screen` | Not specified. Gaps: SEC-2, SEC-5 |

The rubric warns that back-office identity may not exist. In this tree it does, so "admins only" can be implemented. The pasted URL is never fetched (design line 150), so I found no server-side request forgery path there.

## Findings

### SEC-1 "Review again" closes a card held for a secret - Severity: High
- Component: `PlanReviewAgain`, held review cards
- Evidence:
  - The design defines "held" only as `REVIEW` plus the needs-manual label (design lines 8-9) and moves any held card to `DONE` (design line 186).
  - `HoldReview` sets that same label for a reply that contained a secret, plus the reason `secret-held` (`dashboard/prflow.go:1068-1081`).
  - The existing merge path refuses to finish such a card (`dashboard/prflow.go:1022-1029`).
  - `resolveCardLocked` overwrites the reason (`dashboard/prflow.go:840`).
- Attack path: A reviewer reply carries a credential, so nothing is posted and a person must act. An admin who sees only a held card clicks *Review again*. No posted review exists, so the same-commit check lets it run (design lines 175-177). The card closes, its `secret-held` reason is replaced, and the credential may never be rotated. The next round may not mention it.
- Remediation: Refuse in `PlanReviewAgain`, under the lock, when the latest round's `BlockReason` is `RuleSecretHeld`. Give it its own 409 text and hide the button. Add this case to TC-1280 and TC-1281. If a release is wanted, make it a separate, explicit acknowledgement.
- Effort: quick-win

### SEC-2 The backtest can send turns while the AI manager switch is off - Severity: High
- Component: `dashboard review-backtest -send`
- Evidence:
  - The subcommand builds no store (design lines 201-202) but sends through `AIMClient` (design line 213).
  - An `AIMClient` with no switch sends nothing (`dashboard/aimanager.go:83-84`, `:150`, `:164`), and the live switch comes from the store (`dashboard/main.go:283`). To send at all, the subcommand must therefore supply its own always-on flag.
  - BR-77 says GAOS starts no request to ai-manager while the switch is off (`pustaka/docs/product/brd.html:1323`).
  - The `GAOS_LIVE_OK=1` check is only in the wrapper script (design lines 220-221).
- Attack path: Anyone with a shell where the gateway variables are set runs the binary directly. Private code and paid turns go out although an admin turned the switch off. The design mentions neither the bypass nor any GAOS record of these turns.
- Remediation:
  - Read the saved switch and refuse when it is off or unreadable. Otherwise, record an explicit exception to BR-77 in D-146.
  - Enforce `GAOS_LIVE_OK=1` in the binary.
  - Cap `-repeat` and the total number of turns.
  - State that a `Screen` refusal stops that case, and that the egress policy is the deployment's own, including `LocalOnly` (`dashboard/modelconfig.go:88-97`).
  - Test all of these.
- Effort: small

### SEC-3 The split runs after the screen, and its output is not a substring of the screened text - Severity: Medium
- Component: `splitReview`, `afterRun`
- Evidence:
  - The design relies on each comment being a substring of screened text (design lines 115-117). The split also removes the number and anchor, dedents lines, and builds a new heading and bullets (design lines 93-96).
  - The `env-assignment` detector matches only at the start of a line (`dashboard/egress.go:356-357`). The unanchored fallback needs at least 12 characters from a limited set (`dashboard/prreview.go:428`).
- Attack path: A short credential assignment directly after `path:line` is not at the start of a line in the whole body, so it can pass. After the anchor is removed it starts the comment, where the detector would match, but nothing screens it again. Today's single body can already leak the same text, so this is a missed check rather than a new leak.
- Remediation: Run `screenBody` on the summary and on every comment after the split, and call `HoldReview` on any match. Correct the substring claim. Add a test with an assignment directly after the anchor.
- Effort: quick-win

### SEC-4 A model-written `suggestion` block becomes a one-click commit - Severity: Medium
- Component: inline comments on GitHub
- Evidence:
  - Suggested-change blocks are a non-goal (design line 278), but no step prevents them.
  - A comment is the finding's own text (design lines 93-94).
  - `validatePolicyReview` accepts any balanced fence, whatever its language tag (`dashboard/prreview.go:415-423`).
- Attack path: Text in a pull request steers the reviewer into tagging its example fix as `suggestion`. In an inline comment, GitHub shows that as a change that can be committed with one click, under the GAOS review account's name. A person with write access must still accept it.
- Remediation: In `splitReview`, rewrite any fence whose info string starts with `suggestion` (any case, backtick or tilde) to a plain fence. Say so in the contract and add a case to TC-1274.
- Effort: quick-win

### SEC-5 Backtest files can hold unscreened private code, and their safeguards are only in the wrapper - Severity: Medium
- Component: `-cases` and `-out` directories
- Evidence:
  - Without `-send`, the command writes each prompt to `-out` (design line 212). The design does not say whether a prompt that `Screen` refuses is still written.
  - Only the script refuses directories inside this public repository (design lines 220-221).
  - No file mode is specified, and the reply name `<name>.<i>.reply.md` is built from the case name.
- Attack path: An operator runs the subcommand directly with `-out` inside the checkout. Private diffs, possibly with credentials, are then readable by other local users and can be committed to a public repository.
- Remediation: In the binary, resolve symlinks and refuse any case or output directory inside a git work tree. Create directories as 0700 and files as 0600. Write nothing but the detector name for a refused prompt. Restrict case names to a safe character set.
- Effort: small

### SEC-6 Releasing a held review does not record who did it - Severity: Medium
- Component: audit trail of `PlanReviewAgain`
- Evidence:
  - The method signature has no actor (design line 180).
  - `resolveCardLocked` moves the card through `moveTaskLocked`, which sends an empty payload (`dashboard/prflow.go:843`, `dashboard/runner.go:446-448`).
  - The comparable `ReadyReviewCard` does record the actor (`dashboard/reviewnow.go:393`, `:406`).
- Attack path: An admin, or someone using an admin's session, clears a high or critical hold. The event stream shows a rule-driven move, not a person's decision, so it cannot be traced to an account.
- Remediation: Add an `actor` parameter and put `actorAlias(actor)` in the payload of the superseding move and the planning event. Assert it in TC-1281.
- Effort: small

### SEC-7 The pasted reference's letter case can create a second card - Severity: Medium
- Component: `POST /prs/review`, card deduplication
- Evidence:
  - The row is "built from the reference" (design lines 153-154), with no step that restores the canonical name.
  - Product ownership ignores case (`dashboard/prflow.go:496-501`). The card key keeps the case it is given (`dashboard/braintown_consumer.go:136`), and the store's dedup lookup is case-sensitive (`dashboard/api_cards.go:31-33`).
- Attack path: An admin pastes `Owner/Repo#5` for a repository known as `owner/repo`. The precheck finds no card and plans one under the typed case. A later delivery for the same pull request uses the canonical case, misses that card and plans another. That means duplicate reviews and model spend, and lookups by exact key can miss the first card.
- Remediation: After `firstLister`, take the canonical name from the forge's `base.repo.full_name`, check that it still matches the product's entry, and use it for the key, row and claim. Add a mixed-case test followed by a normal delivery.
- Effort: small

### SEC-8 The same-commit check fails open past 100 reviews - Severity: Low
- Component: §5.2, last check
- Evidence:
  - "No such review" lets the round run (design lines 175-177).
  - `pullReviews` reads one page of 100 (`dashboard/github_reviews.go:47-55`). That file says callers must refuse a full page as possibly truncated (`dashboard/github_reviews.go:12-14`), as the revision loop does (`dashboard/prrevision.go:650-652`).
- Attack path: On a pull request with 100 or more reviews, GAOS's own review can fall outside the page. An admin can then review the same commit repeatedly, spending a turn each time.
- Remediation: Refuse with a clear message when the page is full, or read all pages. Add this row to the §5.2 table and to TC-1280.
- Effort: quick-win

## Limits

This was a static review of the document and source. I ran nothing and opened no credential file. GitHub's 422 and suggestion behaviour is taken from general knowledge, not tested here.

Counts: Critical=0 High=2 Medium=5 Low=1
