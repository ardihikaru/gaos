## What this proposes

- **Two switches.** Each product gets two switches on the Auto-fix page, both off after the release.
  - Auto-fix reuses `AutoFix.Enabled`.
  - The unit-test creator uses a new `Master.UnitTestAgent` boolean.
- **The write path.** One new route, `POST /products/{id}/agent-switch`, is limited to auto-fix admins. It calls a new store method, `SetAgentSwitch`, which changes one boolean under the write lock.
- **The reset.** A missing `unitTestAgent` property marks a product last saved before this release. On load, auto-fix is then forced off in memory. The first save of the product makes that permanent.
- **The unit-test gates.** When the creator is off:
  - a merge plans no unit-test card;
  - the API answers `409 agent-off`;
  - the unattended start and the scheduler skip existing cards.
- **What stays allowed.** Running turns are not stopped, and a person may still start a waiting card from the board.

## How the existing system works, per this document

- `AutoFix.Enabled` is the consent read by the dispatch loop, the review fix, the revision loop and the opening of a fix pull request.
- Its only writer is `POST /products/{id}/autofix`, which replaces the whole settings record and has no form in the back office.
- Every merge plans a unit-test card, except in repositories with unit checks or automation repositories. Agent assignment is the only control, and it also gates other roles.
- Settings changes need a session and an address in the admin file. If that file is missing, nobody is an admin.

Both sections could be paraphrased, so there is no comprehension finding.

## Trust boundaries checked

| Boundary | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| browser to dashboard (new route) | HMAC-signed session, `dashboard/auth.go:370-400` | the read-only account refusal and `crossOriginOK` (`dashboard/auth.go:664-690`), then `autoFixAdmin` | 64 KiB body, closed agent list, `formBool` | a refusal; see SEC-5 for the database |
| API client to dashboard | bearer token | product scope and the tasks capability | strict body decoding | see SEC-6 |
| dashboard to forge (write token) | write token | `fixEligible` | `checkFix`, CI-secret check, secret screen | see SEC-1 and SEC-2 |
| dashboard to ArcadeDB | database user | grants | parameterised load | see SEC-4 and SEC-5 |

- **Identity.** My brief says the back-office cookie checks nothing. That is no longer true: `signedIn` now verifies a signed session (`dashboard/auth.go:416-438`). The "admins only" rule can therefore be implemented.
- **New route.** An unlisted route defaults to back-office class (`dashboard/auth.go:648-654`), so it is covered by the session and cross-site checks. I found no bypass, IDOR or injection path in it.
- **Not widened.** The design adds no external origin, no credential and no file an agent may write. The planned event text and log line carry no secret.

## Findings

### SEC-1 A fix written while auto-fix is off can be published later, after the switch goes on - Severity: Medium
- Component: auto-fix switch, boot resume of the fixer
- Evidence: `docs/designs/agent-switches.md:33-36`; `dashboard/autofixpr.go:204-206`; `dashboard/autofixpr.go:475-484`; `dashboard/main.go:672`
- Attack path:
  - While auto-fix is off, a fixer reply is refused and its card stays in Review with the reply stored. Any signed-in account with write access can produce one by starting a waiting fix card.
  - At every boot, `resumeFixPRs` re-reads each fixer card in Review that has no record and passes the stored reply to `afterRun`.
  - If an admin has turned auto-fix on by then, `fixEligible` passes for a defect still in the triaged state. GAOS opens a pull request with the write token from an old reply produced while consent was withdrawn.
  - `checkFix` and the CI checks still apply, which limits the impact. The design says only that the reply "opens no pull request".
- Remediation: State in §2 that a reply refused because auto-fix is off is final. Record that refusal on the card, for example by ending it blocked with an `autofix-off` reason, so the boot job skips it. Add a test covering reply while off, switch on, then restart, with no pull request opened.
- Effort: small

### SEC-2 Turning auto-fix off does not stop a write already in progress - Severity: Medium
- Component: auto-fix switch, forge write path
- Evidence: `docs/designs/agent-switches.md:33-34`; `dashboard/autofixpr.go:193-222`; `dashboard/autofixpr.go:395-412`; `dashboard/prrevision.go:831-893`
- Attack path:
  - `afterRun` reads the settings once, then works for up to five minutes on that copy.
  - An admin who turns auto-fix off in that window, for example because a bad fix is in flight, sees "off". GAOS can still commit, open the pull request, or push a revision onto an existing branch.
  - The later check in both paths, `checkReviewFix`, is not a documented re-check of the switch, and an ordinary defect fix does not run it at all.
- Remediation: Re-read `AutoFixOf` immediately before `commitFiles` or `createPR`, and before `updateRef` in `runRevision`. Refuse if auto-fix is off. Add `autofixpr.go` and `prrevision.go` to §7 and a test that flips the switch between eligibility and the write. If this is declined, §2 must state the window.
- Effort: small

### SEC-3 One click re-arms the write path on an old CI attestation - Severity: Medium
- Component: `SetAgentSwitch`, the page
- Evidence: `docs/designs/agent-switches.md:78-80`; `docs/designs/agent-switches.md:115-118`; `dashboard/handlers_autofix.go:101-119`; `dashboard/autofix.go:168-173`; `dashboard/autofixpr.go:339-346`
- Attack path:
  - Today, enabling auto-fix resubmits the whole record, including the statement that CI exposes no secrets to fix branches.
  - The new switch posts on change and reuses the stored `CIConfirmed` and `CIConfirmedGitLab` values, however old they are.
  - An admin can re-enable agent-written branches after runners or CI variables have changed, or by an accidental click.
  - On GitLab this matters more, because GAOS cannot read the CI variables and relies on the operator's statement.
- Remediation: Make "on" a deliberate step. Show the target repositories, allowed paths, base branch and CI statement, and require a confirmation field that the server checks. Keep "off" as one click.
- Effort: small

### SEC-4 The one-time reset leaves no audit event - Severity: Medium
- Component: load, event log
- Evidence: `docs/designs/agent-switches.md:51-57`; `dashboard/defects.go:749-756`; `dashboard/store_arcade.go:1859-1863`
- Attack path:
  - The reset changes a security-relevant consent, but it only writes a process log line.
  - The next save of the product, for any reason and by any account, then stores `Enabled=false` without an `AutoFixConfigured` event.
  - The append-only log still says auto-fix was last configured as on. An investigator cannot tell from the record who or what turned it off, or when.
- Remediation: Emit one `AutoFixConfigured` event with a system actor and a reset rule when the reset is first persisted. This needs no new event type. Better still, persist the reset and its event once at boot, which also removes the repeated in-memory reset and the rollback ambiguity.
- Effort: small

### SEC-5 "Off" can be reported as saved before it is durable - Severity: Medium
- Component: `ArcadeStore`, `SetAgentSwitch`
- Evidence: `docs/designs/agent-switches.md:71-72`; `dashboard/store_arcade.go:734-751`; `dashboard/store_arcade_retry.go:139`
- Attack path:
  - The design routes the switch through `mutate`, which counts a write still waiting for the database as a success.
  - If the process stops before that write lands, an admin's "off" is lost and the stored "on" returns at the next boot. Automatic dispatch and pull requests then resume, although the admin was told auto-fix was off.
  - I chose Medium over Low because this is the stop control for a privileged path.
- Remediation: Use `mutateDurable` for this method, or tell the admin that the change is applied but not yet stored. Specify the behaviour and test it with the database unavailable.
- Effort: quick-win

### SEC-6 A refused unit-test request still spends a forge read and is never capped - Severity: Low
- Component: external tasks API
- Evidence: `docs/designs/agent-switches.md:96-98`; `dashboard/api_tasks.go:210-219`; `dashboard/api_tasks.go:238`; `dashboard/api_cards.go:345-364`
- Attack path:
  - The new check sits in `PlanAPICard`, which runs after the handler has read the pull request from the forge.
  - A refused request creates no card, so it never counts toward the client's daily cap.
  - A client with a valid token that retries on `409` can use up the shared forge rate limit. Requests are serialised per client, which limits the rate.
- Remediation: Check the switch in `apiTaskCreate` after the existing-card lookup and before `flow.prepare`. Keep the locked check as the authoritative one.
- Effort: quick-win

### SEC-7 Any account with write access can still run an agent an admin turned off - Severity: Medium
- Component: board dispatch, authorisation
- Evidence: `docs/designs/agent-switches.md:35-36`; `dashboard/handlers_board.go:58-78`; `dashboard/board.go:390-392`; `pustaka/docs/product/open-questions.html:917-926`
- Attack path:
  - Only an auto-fix admin can change the switch, but the board's dispatch has no admin check and passes no claim.
  - A non-admin account with write access can start a waiting triage, fix or unit-test card and spend model turns on an agent the admin turned off.
  - Fix pull requests remain blocked by `fixEligible`, subject to SEC-1.
  - The design presents this as intended for "a person" but does not say that the person need not be an admin. I chose Medium over Low because it bypasses an admin-only control.
- Remediation: Require `mv.Admin` to dispatch a card whose agent is off, or record the wider right as an explicit operator decision linked to OQ-37. State on the page that "off" covers automatic work only.
- Effort: small

### SEC-8 A stale page or the old route can silently undo a switch change - Severity: Low
- Component: the new route, the existing settings route
- Evidence: `docs/designs/agent-switches.md:84-85`; `docs/designs/agent-switches.md:108-113`; `dashboard/handlers_autofix.go:136-160`; `dashboard/handlers_aimswitch.go:53-67`
- Attack path:
  - The design prevents a toggle from overwriting settings, but not the reverse. `POST /products/{id}/autofix` still replaces the whole record, including `Enabled`.
  - An admin's script or replayed request that carries `enabled=on` turns auto-fix back on after another admin turned it off.
  - The new route has no revision check, unlike the ai-manager switch, which rejects a stale revision.
- Remediation: Require a revision for "on" and answer `409` when it is stale, following the ai-manager switch. Either make the old route keep the stored `Enabled` value, or document it as a second enable path.
- Effort: small

### SEC-9 Losing the admin file also removes the ability to turn an agent off - Severity: Low
- Component: admin authorisation
- Evidence: `docs/designs/agent-switches.md:112-113`; `dashboard/handlers_autofix.go:33-43`
- Attack path:
  - The design notes that without the file nobody can turn an agent on. The same check also blocks turning one off.
  - If the file is lost or its mode is loosened while auto-fix is on, automatic work continues and no account can stop it from this page.
- Remediation: State this in §6 and name the fallback, such as restoring the file or setting `GAOS_RUNNER=off`. Show a warning on the page when an agent is on and the admin list is unreadable.
- Effort: quick-win

Counts: Critical=0 High=0 Medium=6 Low=3
