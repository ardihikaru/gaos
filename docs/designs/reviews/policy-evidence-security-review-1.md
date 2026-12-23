# policy-evidence: security review 1

Of revision 1, 2026-12-23.

The design has no Blockers. It has two Majors and two Minors, all fixable in the design text plus small code changes. I read the code only: nothing was run, and no env, token or `.claude/` file was opened.

**What this proposes:** an added proposal shows its published policy, up to five matching policy cards from all products, and a 7-day bearer link for admins. The timing sheet shows the sync journey with GitHub links.

**How the existing system works:** API clients plan policy cards, a deterministic worker syncs them, and signed `/ro/` links show one card without sign-in.

### 1. A read-only session can obtain a public link - Major
- **Evidence:**
  - Design line 46 mints the link during a page render "for an auto-fix admin".
  - The page's admin flag is `autoFixAdmin(ss.Email) && !past` (`dashboard/handlers_proposals.go:157`). It ignores `ss.ReadOnly`.
  - The gate blocks read-only sessions only on unsafe methods (`dashboard/auth.go:687`), so a GET that mints passes.
  - The repository-result page already excludes these sessions (`dashboard/handlers_repository_pr.go:377`).
- **Attack path:** a read-only session on an admin account opens the proposal and copies the link. The link works without sign-in for 7 days, even after the session ends. The token has no id and verification has no revocation check (`dashboard/readonly_link.go:32-37`, `80-110`). Every render also mints up to five credentials nobody asked for, and the design records none of them.
- **Fix:**
  - Mint on demand through a POST for one card. The gate then refuses read-only sessions.
  - Reuse `proposalAdmin` (`handlers_proposals.go:374`), and check that the card carries `source:policy`.
  - Log the actor alias, card id and expiry, never the token.
  - If minting stays in the render, at least add `!ss.ReadOnly`.
  - Extend test 4 with a read-only admin session and a replay.

### 2. Evidence from any API client looks like evidence from the portal - Major
- **Evidence:**
  - Design line 9 says the documentation portal posts the events, and line 40 matches on policy id across all products.
  - The route accepts any named client with the tasks capability on its own product (`dashboard/api_tasks.go:147-158`). The policy id is only checked for shape (`dashboard/api_policy.go:94`).
  - `PolicyCards` returns no client (design line 40), and the mock-up shows neither client nor product (lines 24-29).
- **Attack path:** a client registered for product B posts events for `GO-607`. Its card appears as evidence on product A's proposal. As the newest card, it also sets the status in the list (line 20). Five such cards push the genuine ones out of the block, because only the five newest are shown.
- **Fix:**
  - Return the client (`APIOwner`) in `PolicyCard`, and show client and product on every row.
  - Name the portal's client in a setting. Only its cards should drive the list status and count as evidence. Show other cards separately as "from another client", outside the five-card limit.
  - If the setting is empty, show the client and leave the status out of the list.
  - Add a two-client test, including the five-card case.

### 3. A pull request link can point to the wrong repository - Minor
- **Evidence:**
  - Design line 44 links a pull request when its `owner/repo` is in either GitHub setting.
  - Both forges use the same label format, `owner/repo` (`dashboard/policysync_git.go:233` and `:388`). The step stores only that label and the number (`dashboard/policysync.go:394`, `:400`).
- **Impact:** if the Gitea repository has the same `owner/repo` as a listed GitHub repository, its pull request number becomes a link to an unrelated GitHub pull request, shown as evidence. `GAOS_POLICY_REPOS` widens this for no benefit, because the worker opens GitHub pull requests only in `GAOS_POLICY_SYNC_GITHUB_REPO`.
- **Fix:** link only when the label equals `GAOS_POLICY_SYNC_GITHUB_REPO` and differs from `GAOS_POLICY_SYNC_GITEA_REPO`. Otherwise show plain text. Test the equal-name case.

### 4. The shorter lifetime could change the portal's links - Minor
- **Evidence:** `policyViewURL` hard-codes `roMaxTTL` and also serves the portal's answers (`dashboard/api_policy.go:239-254`). Design line 50 only says "a lifetime for the link", and test 4 covers only the 7-day link.
- **Fix:** specify an explicit lifetime parameter, with the portal call passing `roMaxTTL`. Add a test that the portal's `viewUrl` still lasts 30 days.

**Checked, no finding:**
- Showing cards across products matches the accepted no-roles model (`pustaka/docs/product/decision-log.html:1804`).
- `source:policy` is documented as planner-only (`dashboard/labels.go:41-49`), and generic API external ids cannot contain a colon (`dashboard/api_cards.go:95`).
- The policy file path is pattern-checked before it becomes a link (`dashboard/policynumber.go:39`, `:161`).

Counts: Blocker=0 Major=2 Minor=2
