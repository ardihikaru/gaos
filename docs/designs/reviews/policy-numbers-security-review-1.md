# policy-numbers: security review 1

Of revision 1, 2026-12-23.

**What this proposes.** A policy proposal gets a policy series and the next free number, read from `policies/index.json` in the policy repository. The number is saved by **Sync** or **Approve**, and the draft takes the repositories' format.

**How the existing system works, per this document.** The draft is headed `GO-___`, and a person looks up the series and number and edits the format by hand.

I found no Blocker. Paths are relative to `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-policy-numbers`.

## Major

**1. A proposal's *Rule* can start a second policy heading**
- **Evidence:** `docs/designs/policy-numbers.md:95` says titles and rules "are one line, so they cannot start a heading or an anchor". This holds for the title, which follows `## GO-607 — `. It fails for the rule, which stands on its own line below `### Rule` (`dashboard/handlers_proposals.go:294`). `mdProse` escapes only `&`, `<` and `>` (line 259).
- **Attack path:** the rule comes from a model that read an untrusted pull request (`dashboard/policygap.go:304`). A rule beginning `## GO-…` would paste as another policy.
- **Fix:** escape a leading Markdown block marker in the rule (`#`, `-`, `+`, `*`, `>`, `=`, a number with `.` or `)`, or a fence). Correct the sentence in §3.6, and make test 2 use a rule that starts with `## GO-601 —`.

**2. The new code-span exception lets raw HTML through**
- **Evidence:** `docs/designs/policy-numbers.md:95` stops escaping inside a pair of single backticks. In Markdown, a backtick preceded by a backslash does not open a code span. A text with two such backticks passes the "even number, none doubled" check, yet its `<…>` renders as HTML on the published page. Today everything is escaped (`dashboard/handlers_proposals.go:258-260`).
- **Fix:** escape everything when the text contains a backslash directly before a backtick, and add that case to test 2.

**3. Sync can abandon a proposal's own published number**
- **Evidence:** `docs/designs/policy-numbers.md:36` and `:74` recognise the proposal's own policy only by an equal title. The comparison ignores only case and spacing (`dashboard/policyproposals.go:131-134`). Three normal cases can break it:
  - The person edits the title.
  - The person translates it; `:97` leaves the text in the reviewer's language.
  - The title has `<` or `&`, which the draft writes as `&lt;` or `&amp;`. I could not check whether the generator decodes these.
- **Effect:** Sync says "GO-607 is taken" and moves the proposal to GO-608, inviting a duplicate policy.
- **Fix:** compare unescaped titles. When the saved number is published under another title, do not move on automatically. Show that title with two choices: "This is my policy" (go to *Mark as added*) and "Take the next number".

**4. Approve can save a different number from the one chosen**
- **Evidence:** `docs/designs/policy-numbers.md:34` says Approve saves "the shown number". `:76` says it uses the *recommended* series. A series picked in the list without Sync is therefore lost. The Approve form posts only `rev` and `value` (`dashboard/templates/backoffice.html:2074-2080`).
- **Effect:** the recommendation is wrong 23 % (Go) to 47 % (frontend) of the time by the design's own figures (`:68`), yet it becomes "saved" without anyone confirming it.
- **Fix:** Approve posts the selected series and the displayed id. The store saves in that series, and the toast names the number, and says so when it differs from the displayed one. Keep "suggested series, check it" visible until a person has chosen one.

**5. The review token's access to the policy repository is assumed**
- **Evidence:** `docs/designs/policy-numbers.md:49` reads with `ghc`, the `GAOS_GITHUB_TOKEN_FILE` client (`dashboard/main.go:473-474`, `dashboard/github.go:133`). The worker that uses the fallback repository authenticates with the **write** token (`dashboard/policysync.go:64,78,90`). Its working therefore does not show that the review token can read that repository, and "the backend works without it" (`:145`) is unproven.
- **Fix:** add a deploy step that checks the review token has Contents: read on each policy repository. For 401, 403 and 404, the block should say "the review token cannot read owner/repo". Do not fall back to the write token.

## Minor

**6. The shared index read has no defined lifetime**
- **Evidence:** `docs/designs/policy-numbers.md:49-51` gives Sync 8 seconds and a page 4 seconds, and shares one read between them. If the first caller's context is used, a closed tab or the 4-second limit also fails an admin's Sync.
- **Fix:** run the read on a detached 8-second context, with each caller waiting for its own limit. State that a failed Sync also starts the one-minute pause, because the POST renders the page again (`dashboard/handlers_bo.go:1205-1208`).

**7. The repository setting has no exact pattern**
- **Evidence:** `docs/designs/policy-numbers.md:45` says only "`kind=owner/repo`". `url.PathEscape` leaves `..` unchanged, and the fallback's existing check accepts it (`dashboard/policysync_git.go:225`).
- **Fix:** state a strict owner and repository pattern, refuse `.` and `..`, and apply it to the fallback too.

**8. The scope line breaks brace globs**
- **Evidence:** the current draft splits on every comma (`dashboard/handlers_proposals.go:283`), so `src/**/*.{ts,tsx}` becomes two broken paths. `docs/designs/policy-numbers.md:89` would then add a repository name to each. It also does not say how GAOS knows that a path already has one.
- **Fix:** split only on commas outside braces. Add the newest occurrence's repository name unless the first folder equals it, and add no prefix when there is no occurrence repository.

**9. *Mark as added* can take another proposal's saved number**
- **Evidence:** `docs/designs/policy-numbers.md:35` promises this cannot happen, but the `add` action checks only the id's form and prefix (`dashboard/policyproposals.go:357-362`).
- **Fix:** refuse an id that another proposal holds, and name that proposal.

Counts: Blocker=0 Major=5 Minor=4
