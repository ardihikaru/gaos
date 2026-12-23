## What this proposes

- **Goal.** A card's timing sheet gains an "AI progress" section. It shows whether the latest attempt is being sent, waiting for a slot in ai-manager, being worked on, or finished. While the card is in Working, the sheet refreshes every 3 seconds.
- **Data source.** The data comes from the 202 body of the poll GAOS already makes, so there is no new outbound call. The adapter keeps it in a memory map of at most 256 entries, and the store joins it to the card's timing under its read lock.
- **New surface.** One back-office route, `GET /ui/timing/{id}/{taskId}/live`, and an `i` button on every card and table row that opens the existing sheet.
- **Unchanged.** No new event type, status, schema statement, setting or outbound call. The JSON timing route and the read-only product view stay as they are.

## How the existing system works, per this document

- GAOS submits a turn to ai-manager under a deterministic request id, gets a 202, and polls `/v1/requests/{id}/result`. A fallback chain step uses the same id plus `.s1`, `.s2` and so on.
- The 202 body names `pending` or `processing` with times, and the client discards it today.
- The timing sheet is a server-rendered snapshot, opened by the lead-time chip. It is built from an allowlist that keeps request, session and workspace ids out of the browser.
- Back-office routes call `requireBO`.

## Trust boundaries walked

| Boundary | Touched | Result |
|---|---|---|
| Browser to dashboard | Yes, one new GET | **Authentication:** a signed session (HMAC, expiry, account fingerprint) checked at the gate for every route that is not public or bearer (`dashboard/auth.go:370-400`, `:668-690`). `signedIn()` no longer accepts any cookie. **Authorisation:** any account, including read-only ones, sees any product, as the sheet does today. **Validation:** SEC-3 and SEC-6. **Failure:** SEC-1 and SEC-2. |
| Dashboard to ai-manager | The same call; more of its answer is read | No new request, credential or egress path, so BR-32 is untouched. The new input is SEC-5. |
| Dashboard to ArcadeDB | No | `CardTiming` reads the in-memory projection (`dashboard/store_arcade_blueprint.go:54-56`). |
| Gateway to provider, public edge, repository to host | No | No new origin, credential, deploy change or hostname. |

These abuse cases were checked and raised no finding:

- **Forged request:** the route is a GET that writes nothing.
- **Session extension by polling:** the expiry is absolute, and only the login cookie sets it (`dashboard/auth.go:545-551`).
- **Oversized body:** already capped at 8 MiB (`dashboard/aimanager.go:230`).
- **Markup in the status:** only two known values are kept (design line 77).
- **Memory growth:** the map is bounded (design line 83).
- **Closed catalog (BR-05):** respected.

## Findings

### SEC-1 An expired session leaves the card on screen and polls 401 without end - Severity: Medium
- Component: `/live` route and `timing-live` template, session expiry
- Evidence: `docs/designs/card-live-timeline.md:58`, `:114`, `:123`, `:174`; `dashboard/auth.go:668-674`; `dashboard/handlers_bo.go:132-134`; `dashboard/templates/page.html:16`; `dashboard/static/app.css:734`, `:1036`
- Attack path: The design defines how polling stops for a finished card and for a deleted card, but not for a session that ends while the sheet is open.
  - The 401 answer swaps only the login sheet, out of band. It does not replace `tmLive`, so the trigger survives and fires every 3 seconds while the dialog is open and the tab visible.
  - The login sheet has z-index 60 and the dialog 70, so the sign-in prompt appears behind the dialog.
  - Someone at an unattended screen can keep reading the card's title, history, attempts and cost after the session has expired or been signed out elsewhere. Nothing visible says the session is over.
  - TC-1357 checks only that the 401 body has no card data, not that the open dialog is cleared or the poll ends.
  - I rated this Medium rather than Low because it is a missing end state on an authenticated view.
- Remediation: Specify the signed-out case in §3.5 and §3.6. On a 401 to this poll, close and empty `#timingModal`, which removes the trigger and reveals the login sheet. The gate answers before the handler runs, so this needs either a client rule for a 401 from `.tm-live` or an emptied `timing-modal` in the signed-out answer. Extend TC-1357 or TC-1359 to assert it.
- Effort: small

### SEC-2 A 3-second poll repeats whole-product work with no server-side bound - Severity: Medium
- Component: `/live` route, `MemStore.CardTiming`
- Evidence: `docs/designs/card-live-timeline.md:58`, `:91`, `:114`; `dashboard/timing.go:482-500`, `:532-550`; `dashboard/handlers_bo.go:1026-1045`; `dashboard/main.go:1014-1028`; existing 30-second polls at `dashboard/templates/backoffice.html:1650`, `:1902`, `:2157`
- Attack path: `CardTiming` recomputes the timing of every card of the product and scans every run, under the store's read lock. The sheet handler adds a product list, a board card and a full view snapshot.
  - The design runs this ten times as often as the existing polls and states no cost.
  - The interval, `hx-sync` and hidden-tab test are browser-side only. Any signed-in account, including a read-only one, can call the route faster or from many tabs.
  - The cost grows with the product's history. Go's read-write lock makes new readers wait behind a waiting writer, so long reads delay moves and dispatches too.
- Remediation: State the cost in the design and bound it on the server.
  - Compute only the requested card for `/live`, as `decorateCardsTiming` does for given cards (`dashboard/board_page.go:694-706`).
  - Refresh the workflow line only when the sheet opens and on the final refresh, or cache it per product for a few seconds.
  - Say that the handler does not build the full page view.
- Effort: small

### SEC-3 The `said` parameter has no stated validation - Severity: Low
- Component: `/live` route input
- Evidence: `docs/designs/card-live-timeline.md:130`
- Attack path: `said` is the route's only free-form input. The design lists five codes but not what happens to any other value, nor that the next `LiveURL` is built from the server's own state. An implementer who copies the received value into the next `hx-get` would reflect caller-controlled text into a URL the page requests repeatedly. Template escaping prevents markup injection but not added query parameters.
- Remediation: State that `said` is compared with the five codes only, that anything else counts as "nothing said", and that it is never echoed, logged or used to build `LiveURL`. Add an unknown-value case to TC-1357.
- Effort: quick-win

### SEC-4 The allowlist is widened without saying so, and the JSON boundary has no test - Severity: Low
- Component: `AIProgress`, `CardTiming.Live`
- Evidence: `docs/designs/card-live-timeline.md:91`, `:93`, `:97-110`, `:174`, `:184`; `dashboard/timing.go:73-77`
- Attack path: The design says `AIProgress` follows the allowlist rule of `AttemptTiming`. That rule also excludes the failure signature, which the design leaves out of its list while adding a reason code derived from it.
  - The fixed sentences are a sound control, but only if the field never holds the raw signature.
  - The promise that the JSON route does not change rests on one struct tag. No listed test asserts it, so a later edit to the tag would publish the field silently.
- Remediation: Say in §3.3 that this is a deliberate, narrow exception. Map the signature to a closed set inside the store, with every unknown value becoming "other", so the raw text never enters `AIProgress`. Add an assertion that the JSON timing answer has no progress field.
- Effort: quick-win

### SEC-5 Missing or implausible gateway times have no rule - Severity: Low
- Component: 202 body decoding and duration maths
- Evidence: `docs/designs/card-live-timeline.md:70-71`, `:77`, `:95`, `:171`, `:173`; `dashboard/timing.go:386-399`
- Attack path: An unparsed time becomes 0, but §3.3 computes waiting as `StartedAt - CreatedAt` and working as now minus `StartedAt` without excluding 0.
  - A `processing` reply with a missing or broken time would show a duration of decades. Only negative results are handled.
  - A faulty gateway, or a proxy answering 202 in its place, could therefore make the sheet state something false, which the design says it never does.
- Remediation: Show no duration when either operand is 0. Treat a time later than now, or well before the run's own `StartedAt`, as not said. State that an undecodable body is never logged. Add these cases to TC-1354 and TC-1356.
- Effort: quick-win

### SEC-6 The latest run's product filter is not stated - Severity: Low
- Component: `MemStore.CardTiming`, choice of run
- Evidence: `docs/designs/card-live-timeline.md:91`; `dashboard/timing.go:484-487`; `dashboard/store_mem.go:1335-1344`
- Attack path: The timing code selects runs by product and task. The nearby helper `runsFor` selects by task id alone. The design says only "the latest run", so an implementer could use the helper. If two products ever held the same task id, one card would show the other product's attempt number, provider and state.
- Remediation: State that the run comes from the same product-filtered set the timing already uses. Extend `TestCardTimingIgnoresOtherTasksAndProducts` (`dashboard/timing_test.go:146`) to cover `Live`.
- Effort: quick-win

### SEC-7 The live answer is not marked `no-store` - Severity: Low
- Component: `/live` route response headers
- Evidence: `docs/designs/card-live-timeline.md:112-114`; `dashboard/handlers_bo.go:1021-1046`; sibling fragments at `dashboard/autofix_view.go:1160`, `dashboard/prview.go:601`, `dashboard/traffic_view.go:788`
- Attack path: The other live fragments cited set `Cache-Control: no-store`. The timing sheet does not, and the design says the new route behaves "like the sheet". Without the header, a browser or misconfigured intermediary may keep signed-in card data after sign-out, or serve a stale state as live.
- Remediation: Set `Cache-Control: no-store` on the new route and on the sheet, and assert both in TC-1357.
- Effort: quick-win

## Unverifiable from here

- ai-manager's 202 contract (design lines 24-25) is in another repository, as the design itself says. SEC-5 matters more if that contract is wrong.

Counts: Critical=0 High=0 Medium=2 Low=5
