# security lens, round 1 — docs/designs/pr-resync-and-drawer.md

## What this proposes

Two changes to the back office's Pull requests page (`/app/prs`):

1. **A drawer-only route**, `GET /ui/bo/prs/drawer`. It sits behind `requireBO` and is built from the same `prPage` builder as the page. It returns one out-of-band `#prsDrawerSlot` element and, on htmx requests, sets `HX-Replace-Url`. The row links and close links point their `hx-get` at it. A small JS listener moves the `is-open` row highlight on the client.
2. **A Re-sync button**, `POST /products/{id}/prs/resync`. It appears on review rows that were alerted for a missing task code and still name none. Any signed-in back-office account may press it. It calls a new `fixPRPoller.ResyncRow`, which:
   - checks that the product still follows the repository;
   - applies a 30-second cooldown per row, held in memory;
   - reads the pull request once from the forge, with a 15-second timeout;
   - runs the moved poll tail `recordRow` (`ApplyBundleLinks` → `AdvancePullRequest` → `maybeAlert` / `maybeAlertUnknown`).

   Unlike a poll, it skips the final-state stop, the age stop and the schedule. So **merged and closed rows are read again**. A code found there gives the row a `task:<code>` bundle key, and the next bundle pass may plan a test-planner card. The design claims this needs no decision-log entry and no BRD change (design:228-229).

## How the existing system works, per this document

- The poller reads review rows on a schedule: every 5 minutes for 7 days, then hourly. It stops at a final state (`fixprpoll.go:367`) and at the row's age limit.
- The template is parsed before `AdvancePullRequest` records `CheckedAt` (BR-64, TC-851).
- The missing-code alert is recorded first and never repeated. Both alerts skip final rows (`bundles.go:492-493`, `529`).
- A bundle that is complete and not yet planned gets one test-planner card (D-100).
- Opening a drawer today goes through `handleBOView`, which re-renders the whole sheet out of band.
- Back-office POSTs pass the gate's session check and cross-origin check (`auth.go:612-635`).
- The retarget and close routes also require the auto-fix admin list (`handlers_prs.go:58`, `141`). The new route does not.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | Far side fails |
|---|---|---|---|---|
| operator browser → dashboard (drawer GET) | signed session cookie, HMAC-verified (`auth.go:380-396`). **The rubric's premise that `signedIn()` accepts any cookie is out of date.** | any session | `open` is used only when it equals a listed row key; `boundValue`; `prHref` encoding | 401 login sheet |
| operator browser → dashboard (resync POST) | session + `crossOriginOK` + SameSite=Lax (`auth.go:507`) | **any session** | row lookup by exact `Key`; `Kind == review`; `prStillNoTaskCode` | toasts 404/409/503 |
| dashboard → forge (read token) | the per-repo read token | product follows the repository | `parsePRTemplate`; task code limited to `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$` (`prtemplate.go:31`) | 502 toast; back-off deliberately not touched |
| dashboard → store | the store | **none: `p.st` is the raw store, not `s.mut(r)`** | — | — |
| resync → bundle pass → test-planner card → agent, tracker, WhatsApp | — | D-100 / BR-56 autorun rules | context fenced with a nonce (D-100 (4)); tracker `check` before any write-back (`testplanner.go:328`) | — |

Abuse cases I checked and **found no finding for**:
- Path traversal and injection through `key`: it is used only in an equality match.
- XSS through the toast: the task code is regex-bounded and rendered by `html/template`.
- Header injection through `HX-Replace-Url`: `sitePrefix` is sanitised (`render.go:228-245`), and `open` is bounded and URL-encoded.
- IDOR: the back office has no product scoping. Every account sees every product through `prPage`.
- Route class: the new patterns fall to `classBackOffice` by default (`auth.go:596-602`, `main.go:708-811`).
- Oversized payload: the body is capped at 8 KiB.
- Credential committed: none.

---

### SEC-1 Re-sync of a final row is a new trigger for an unattended agent card, open to any account and mis-described as "what the poller does anyway" - Severity: High
- Component: authorisation of `POST /products/{id}/prs/resync`; D-100 bundle planning
- Evidence: design:114-117 ("it only reads from the forge and records what the forge says, which the poller does anyway"); design:181-186; design:228-229 ("No decision-log entry"); `dashboard/fixprpoll.go:367` (the poller never reads a final row); `dashboard/bundles.go:102-112` (a code sets `task:<code>` and replaces the `pr:` keys of other rows); `dashboard/bundles.go:439-447` (a complete bundle plans a card); `pustaka/docs/product/decision-log.html:2140` (D-100 (3) "the poller … is the source of truth for merged"; (4) the test-planner card is "started unattended like an API card"); `pustaka/docs/product/brd.html:1307` (BR-56: a bundle card with `autoDispatch` on an autorun product is dispatched by GAOS itself); `dashboard/handlers_prs.go:58`, `141` (the other two PR-page POSTs are admin-gated).
- Attack path: Anyone who can edit a pull request body after merge, meaning the author or a collaborator, can add a code-shaped string, link lines and "what QA should test" notes. Nobody reviews that text, because review happens before merge. Today that text is never read. With this design, **any** signed-in back-office account presses Re-sync and the edit is ingested. The row gets `task:<code>` and may move other unplanned rows into its bundle (`bundles.go:105-110`). Ten minutes later the bundle pass plans a test-planner card that may run unattended under BR-56. That run spends model budget, writes draft cases to the QA tool and, if the tracker confirms the code, posts a comment on that task and a WhatsApp line (`testplanner.go:337-346`). The unknown-code alert is skipped for final rows (`bundles.go:529`), so a wrong code on a merged row is never flagged to the author. The design says this is "the same thing that would have happened had the author written the code before the merge" (design:183-185). That is true only when the edit happens before merge. After merge it crosses a boundary the poller deliberately does not cross. I was torn between Medium and High and chose High: this is a missing control on a path that ends in an unattended agent dispatch and outbound writes.
- Remediation: Choose one and write it into the design.
  - (a) Restrict the re-sync of a **final** row to the auto-fix admin list, as the retarget and close routes are, and keep open rows available to any account.
  - (b) Have a bundle that gained its key through a final-row re-sync plan its card held (not `autoDispatch`) until an operator releases it.

  In either case, add a decision-log entry that amends D-100 (3) for final rows, and fix the "the poller does anyway" sentence. Add a test that a re-sync of a merged row by a non-admin is refused, or plans a held card.
- Effort: small

### SEC-2 ResyncRow writes through the raw store and bypasses replay's read-only guard - Severity: Medium
- Component: store mutation path
- Evidence: design:164-174 (`p.st.PullRequests`, then `recordRow` → `ApplyBundleLinks` / `AdvancePullRequest`); `dashboard/main.go:164-170` (`s.mut(r)` returns `readOnly` during replay); `dashboard/store.go:487` and `dashboard/pullrequests.go:260` (`readOnly` refuses both mutations); `dashboard/fixprpoll.go:196-199` (`Pass` stops entirely during replay); `dashboard/handlers_prs.go:145-149` (`handleCloseFixPR` refuses in replay before any forge call).
- Attack path: While the floor is in replay, a signed-in account presses Re-sync. The handler has no replay check, and the poller's `p.st` is the live store, so the template, bundle key and state are written. The bundle pass then plans on them once live resumes. This breaks the invariant "The floor is in replay. Return to live before changing anything." (`store.go:423`), which every other mutating back-office route enforces. TC-1038 does not cover it.
- Remediation: In `handlePRResync`, refuse with the replay toast before the forge read when `s.mut(r)` is `readOnly` (409, as `handleCloseFixPR` does). Also check `Snapshot().Stats.Replay` at the top of `ResyncRow`. Add the negative case to TC-1038.
- Effort: quick-win

### SEC-3 No global cap on interactive forge reads; per-row cooldown only, and the failure back-off is deliberately bypassed - Severity: Medium
- Component: dashboard → forge (shared read token)
- Evidence: design:168-173 (a 30 s cooldown per `key`, and "the back-off maps … are **not** touched"); `dashboard/fixprpoll.go:396-402` (the poll's exponential back-off, which exists to protect the token and the forge).
- Attack path: A signed-in account, or a script holding one session cookie, cycles through every eligible row every 30 seconds. That is 120 reads per row per hour on the same read token the poller, the bundle pass and the reviewer use. On an instance with many alerted rows this can use up the forge's hourly quota and stop all polling. While the forge is failing, presses keep hitting it even though the poller has backed off. The design gives its "up to ten forge reads per click" as the reason to reject a page-wide button (design:236-237), but the per-row design has no aggregate bound either.
- Remediation: Add a per-product (or per-instance) token bucket for re-sync, for example at most N per minute, answered 429. Refuse re-sync while `p.fails[row]` or `p.status.LastError` shows the forge is failing, or honour `p.due` for failure back-off only. State the limit in the design and test it in TC-1038.
- Effort: small

### SEC-4 Re-sync of an open row can post a GitHub comment and a WhatsApp line, and that case is unstated and untested - Severity: Low
- Component: outbound writes through the alert path
- Evidence: design:178-180 (the statement "sends nothing" covers merged rows only); `dashboard/bundles.go:528-559` (`maybeAlertUnknown` fires on an open row once it names a code the tracker does not know); design:216 (TC-1037 covers only a merged row).
- Attack path: Any account presses Re-sync on an open alerted row whose new code is unknown to the tracker. GAOS posts a comment through the forge write identity and a WhatsApp line. This is bounded to once per row because the alert is recorded first. It is still an outbound write from an interactive, non-admin button, and the design does not mention it.
- Remediation: State the open-row behaviour explicitly in §2.2 "What is deliberately the same", and add an open-row case to TC-1037 that asserts at most one unknown-code alert.
- Effort: quick-win

### SEC-5 Concurrent resync and poll of the same open row can record an older forge read last - Severity: Low
- Component: store integrity
- Evidence: design:168-174 (the cooldown is keyed in `resyncAt` and does not consult `p.due["row:"+key]`); `dashboard/fixprpoll.go:382-425` (`pollRow` reads outside the lock, then writes).
- Attack path: For an open alerted row, a poll read and a re-sync read can interleave so that the older read writes `State` and `CheckedAt` last. There is no exploit beyond briefly stale data, but it is an unstated race on a write path.
- Remediation: Hold a per-row in-flight marker shared by `pollRow` and `ResyncRow`, or skip the re-sync while a poll of that row is in flight. Say which one in the design.
- Effort: small

### SEC-6 The error-logging rule is not implementable as written, and the sibling handlers echo `err.Error()` to the page - Severity: Low
- Component: secret and detail leakage into logs and toasts
- Evidence: design:133-134 ("the error class goes to the log via the poller's `logf`"); design:188-189 (the `prResyncer` interface exposes only `ResyncRow`, so the handler has no `logf`); `dashboard/handlers_prs.go:97`, `123`, `223` (the retarget and close handlers send `err.Error()` to the toast).
- Attack path: An implementer following the nearby pattern logs or shows the raw error, which may contain the forge URL or response text. The design names no log site and no `ghErrorClass` call.
- Remediation: Specify that `ResyncRow` itself calls `p.logf("pull requests: re-sync of %s#%d failed: %s", …, ghErrorClass(err))`, and that the handler never sends `err.Error()` to any toast. Add an assertion to TC-1038 that the 502 body contains no error text.
- Effort: quick-win

Counts: Critical=0 High=1 Medium=2 Low=3
