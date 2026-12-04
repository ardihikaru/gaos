# security lens, round 2 — docs/designs/pr-resync-and-drawer.md

# Security lens, round 2: docs/designs/pr-resync-and-drawer.md

## What this proposes

Two changes to the back office's Pull requests page.

1. **A drawer-only route, `GET /ui/bo/prs/drawer`.** It uses the same `prPage` builder as the page and answers one out-of-band `#prsDrawerSlot`. It sets `HX-Replace-Url` to the bounded `open` address. A `quiet=1` refresh never moves the address. The row and close links point their `hx-get` at the route, and a client function `prsDrawerState()` moves the row highlight after the drawer or the 30 s poll swaps.
2. **A Re-sync button, `POST /products/{id}/prs/resync`, under new decision D-123.**
   - The form carries one field, `key`.
   - Only accounts on the auto-fix admin list see the button or may use the route.
   - It works only on a review row of a template-listed product that was alerted for a missing code and still has no code and no bundle key.
   - Every refusal is a fixed-text 4xx toast. Replay is refused in the handler and again in `ResyncRow`.
   - There is a 10-per-minute cap per instance, and a per-row `busy` marker shared with `pollRow`.
   - One forge read with a 15 s timeout. Its error goes to the log only as `ghErrorClass`.
   - An open row goes through `recordRow`, which is exactly a poll read. A merged or closed row records only its template through `ApplyBundleLinks`: no state change, no `CheckedAt`, no alert.
   - On success the route answers `HX-Trigger: prs-changed`, so the list and an open drawer refresh themselves from their own addresses.
   - No event is written. The actor and the row go to a log line.

## How the existing system works, per this document

- The poller stops reading a row at a final state, stops after 90 days, and reads hourly after 7 days (`fixprpoll.go:366-381`). So a code written into a merged pull request's body is never seen.
- The template is read before `AdvancePullRequest` (BR-64). Both alerts skip final rows. An alert is recorded before it is sent and is never repeated.
- A complete bundle (every member merged or closed, one at least merged, the newest member at least 10 minutes in the bundle) gets one test-planner card, started unattended (D-100(4), BR-56).
- The retarget and close routes are gated by the admin list, and close refuses during replay (`handlers_prs.go:58`, `141`, `145-149`).
- Opening a drawer today re-renders the whole sheet out of band through `handleBOView`.

## Trust boundaries walked

| Boundary | Authenticates | Authorises | Validates | Far side fails |
|---|---|---|---|---|
| browser → drawer GET | HMAC-checked session from the gate (`auth.go:616-634`). The rubric's line that the cookie "checks nothing" is out of date. | any session (read-only) | `open` matched against listed keys; `boundValue`; `prHref` encoding | 401 |
| browser → resync POST | session, `crossOriginOK` (`auth.go:612`, `643-660`) | `autoFixAdmin` (a mode-600 file, `handlers_autofix.go:18-38`) | 8 KiB body cap; exact `Key` match within `PullRequests(ctx, id)`; kind, product and state preconditions | 4xx toasts |
| dashboard → forge (shared read token) | per-repo read token | product follows the repository | `parsePRTemplate`: code regex, 20-link cap, `screenBody` on the notes | 424, logged as an error class |
| resync → store (raw `p.st`) | — | replay check (`Snapshot`) | `ApplyBundleLinks` key rules | — |
| bundle pass → test-planner card → agent, QA tool, tracker, WhatsApp | — | BR-56 autorun | notes fenced with a nonce (`bundles.go:280-323`) | — |

Round-1 items checked and closed: the admin gate (SEC-1), the replay refusal (SEC-2), the instance cap (SEC-3), the open-row alert stated (SEC-4), the busy marker (SEC-5), and the fixed-text toasts plus the `ghErrorClass` log (SEC-6).

I also checked these and found nothing:
- XSS through the toast or the hidden `key`: `html/template` escapes them and the code is regex-bounded.
- Header injection through `HX-Replace-Url`.
- IDOR: the key lookup is scoped by the `id` in the path.
- Path traversal: `PathEscape` is used.
- Route class: both routes fall to `classBackOffice`.
- Oversized payload.
- Credentials committed: none.
- Published content: the docs-page change in row 17 adds no hostname or topology.

---

### SEC-1 A final-row re-sync whose body adds only links forms a new bundle and an unattended card, and both the design and the toast say it does not - Severity: Medium
- Component: D-123 scope; `ApplyBundleLinks` on a final row; operator feedback
- Evidence:
  - The design's account of what can happen: design:240-249 ("Final row, body now names a code …", then "Nothing else") and design:288-289 (D-123(2) "a code found completes the bundle").
  - The success toast: design:181 ("The pull request still names no task code.").
  - What the code does: `dashboard/bundles.go:113-131` (a row with no key and with links gets `pr:<self>`); `dashboard/bundles.go:134-140` (every linked row with no key and no code, merged ones included, adopts that key); `dashboard/bundles.go:376-407` (the bundle pass then fetches up to 20 linked pull requests from the forge, `prtemplate.go:26`, and creates rows for them); `dashboard/bundles.go:439-447` (a complete bundle is planned); `dashboard/bundles.go:191` (`AutoDispatch: true`).
  - A wrong citation: design:244-245 says "unplanned `pr:` rows keyed to it move with it (`bundles.go:104-110`)". That supersede branch needs an existing `pr:` key, and step 7 (`prStillNoTaskCode`, `prview.go:422-424`) guarantees the row has none.
- Attack path:
  1. The author or a collaborator edits a merged pull request's body after the review and adds only link lines, no code.
  2. An admin presses Re-sync, trusting the documented behaviour.
  3. The toast reports that nothing was found.
  4. The merged row now carries `pr:<self>`. Every unkeyed merged row it names joins the bundle, the bundle pass reads up to 20 more pull requests, and 10 minutes later an unattended test-planner card runs. It spends model budget and writes draft cases to the QA tool over pull requests whose post-merge grouping nobody reviewed.

  The admin gate still applies, so this is not a bypass. But the admin's decision is made on a description that leaves this path out, and the screen shows the opposite of what happened.
- Remediation (pick one):
  - (a) For final rows, apply only the `TaskCode` part: pass a template with `Links` cleared to `ApplyBundleLinks`, or add a `codeOnly` mode.
  - (b) State the links-only path in §2.2 and in D-123(2), and make the toast report the bundle key the row now has ("No task code; this pull request now bundles with N others as pr:…").

  Either way, correct the 104-110 citation and add a TC: a merged row whose body gains only links.
- Effort: small

### SEC-2 The re-sync is an operator decision with downstream agent effects, but it is recorded only in stdout, and D-092(2) is cited for the opposite of what it says - Severity: Medium
- Component: audit and attribution (BR-02, BR-05, D-092(2))
- Evidence:
  - The design: design:249 ("no event … the actor is in the log line"), design:290 (D-123(3)), design:359 (an event declined).
  - What the rules say: `pustaka/docs/product/decision-log.html:1997-1999` (D-092(2): a copy of GitHub's state is a cache fill, but "every decision of an operator emits one"); `pustaka/docs/product/brd.html:1227` (BR-02).
  - The precedent: `dashboard/handlers_prs.go:114` (the sibling retarget passes `ss.Email` into a store mutation that emits an event).
  - What the planned card records: `dashboard/bundles.go:193` (the card's planning event names the bundle, not the admin who caused it).
- Attack path: A re-sync is not the poller refreshing a cache. A named admin chooses to make GAOS ingest a body the poller deliberately stopped reading, and that choice can end in an unattended agent run. Afterwards, the only record tying that run to the admin is a process log line, which can be rotated and is not part of the floor's record. Replay and the event history show a bundle card appearing on a merged row with no cause. The design also says it relies on D-092(2), but D-092(2) asks for an event for exactly this kind of operator decision.
- Remediation (pick one):
  - (a) Record the actor on the row (for example `ResyncedBy` and `ResyncedAt` on `PullRequest`, written by `ApplyBundleLinks`'s caller) and have the bundle card's planning event carry it.
  - (b) Keep "no event", but write D-123 as an explicit amendment of D-092(2) ("an admin's re-sync is a cache fill, attributed only in the log"), so the exception is a recorded decision and not a citation of a rule that says otherwise.
- Effort: small (option b: quick-win)

### SEC-3 The replay guard is checked once before a 15 s forge read, then the write goes through the raw store - Severity: Low
- Component: store mutation path during replay
- Evidence:
  - The single check: design:217-218 (step 1 checks `Snapshot().Stats.Replay` once).
  - The write that follows: design:226 (a read of up to 15 s) and design:230-235 (`ApplyBundleLinks` / `recordRow` on `p.st`).
  - The store does not refuse: `dashboard/bundles.go:73-78` (`ApplyBundleLinks` has no replay check of its own).
  - The poll has the same gap: `dashboard/fixprpoll.go:196-199` (`Pass` checks replay only at its top).
- Attack path: An operator enters replay while a re-sync's forge read is in flight. The row's template and bundle key are then written to the live store during replay. This matches the poller's existing window, so the exposure is small. It is still the one write path in this design that a person starts by hand.
- Remediation: Check `Snapshot().Stats.Replay` again after the forge read and before the write in `ResyncRow`, answering `errResyncReplay`. Alternatively, state that this race is accepted and that it is the same as the poller's.
- Effort: quick-win

### SEC-4 The first log line in the dashboard to carry an account's email address - Severity: Low
- Component: logs and personal data
- Evidence: design:236-238 (`p.logf("… re-sync of %s#%d by %s …", …)` with `ss.Email`). A grep of `dashboard/*.go` for `logf`/`log.Printf` lines with an email argument finds none besides `dashboard/auth.go:186`, which logs only a line number.
- Attack path: Anyone who can read the container logs, a wider audience than the back office, now gets operators' addresses. The logs are also not covered by the private-string handling in D-085/D-118. The attribution need is real (SEC-2), but the log is the wrong place to meet it.
- Remediation: If SEC-2 moves the actor into the record, log only that the row was re-synced. Otherwise log a stable non-PII handle (for example a short hash of the email), and state the choice in the design.
- Effort: quick-win

### SEC-5 The re-sync's follow-on forge reads are outside the 10-a-minute cap - Severity: Low
- Component: dashboard → forge (shared read token)
- Evidence:
  - The cap's justification: design:222-224 (it covers only the `pullState` read, and claims to sit below one poll pass).
  - The reads it does not count: `dashboard/bundles.go:389` and `398` (`pullRequest` and `pullFiles` for each new link); `dashboard/prtemplate.go:26` (up to 20 links).
- Attack path: Each re-synced row can add up to 20 new links. The next bundle pass then makes up to 40 more forge reads on the shared token. The damage is bounded: a row stops qualifying once it has a key (`prview.go:422-424`), and the operator observation counts only 12 alerted rows. But the design's claim that the cap is "below one poll pass" leaves out this multiplier.
- Remediation: Restate the bound as "10 template reads a minute, plus at most 40 link reads per re-synced row in the next bundle pass". Remediation (a) of SEC-1 removes the multiplier for final rows.
- Effort: quick-win

Counts: Critical=0 High=0 Medium=2 Low=3
