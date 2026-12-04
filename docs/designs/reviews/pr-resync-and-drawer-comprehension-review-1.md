# comprehension lens, round 1 — docs/designs/pr-resync-and-drawer.md

## Paraphrase

**What this proposes**

1. **A route that renders only the drawer.** `GET /ui/bo/prs/drawer` is gated like the 30-second poll. It builds the page model with the same `prPage` builder and returns one out-of-band element, `#prsDrawerSlot`. That element wraps the existing `prs-drawer` template. The route also sets `HX-Replace-Url` so the address bar still names the open row. `bo-prs` switches to the new slot template, and CSS `display:contents` keeps the grid unchanged. The row link and the drawer's close link point their `hx-get` at the new route, while `href` stays the full-page address. A new JS listener on `htmx:oobAfterSwap` sets the `has-drawer` class and the row highlight (`is-open` / `aria-current`) on the client. It also runs after the 30-second list poll, which today drops the highlight.
2. **A Re-sync button.** `POST /products/{id}/prs/resync` is open to any signed-in back-office account. It appears on review rows, and in the drawer, that were alerted for a missing task code and still have no code and no bundle. The handler checks the session, the row, that the row still has no task code, and that a poller exists. It then calls a new `fixPRPoller.ResyncRow`. That method checks the repository is still followed, applies a 30-second cooldown per row, reads the pull request from the forge with a 15-second timeout, and records the result through `recordRow`. `recordRow` is a new function split out of the existing `pollRow`, with the same order: template, then `ApplyBundleLinks`, then `AdvancePullRequest`, then the two alerts. The reply carries three out-of-band elements: the list, the drawer slot and a toast.
3. Four tests (TC-1035…1038), updated counts, version 0.83.0, and no decision-log or BRD entry.

**How the existing system works, per this document**

- The "no task code" chip shows while a row is alerted and has no `TaskCode` and no `BundleKey`.
- The poller never reads merged or closed rows again. It reads open rows older than 7 days only hourly.
- Opening or closing a drawer currently fetches `ui/bo/prs?…&open=`. `handleBOView` answers that with the whole sheet out of band.
- The 30-second poll re-renders `#prsLive` with `open` removed.
- Esc clicks the drawer's close link, and focus follows `data-fresh`.
- Alerts never repeat and are skipped for merged or closed rows. "Planned is final" for bundles.

## Verification notes

I checked these claims against the code and they hold:

- `prview.go`: lines 422, 511–521 and 193/196, and lines 1563, 1617, 1799/1800 and 1805 in `backoffice.html`.
- `fixprpoll.go`: lines 367, 371 and 378–381.
- `main.go`: lines 596–597, 747 and 749.
- `urls.go`: lines 231 and 251–254.
- `auth.go:612`, `handlers_prs.go:11-13` and `53-57`, `render.go:107`, `chrome.html:59`.
- `app.js`: lines 726, 735–739 and 741.
- `app.css:1994`.
- `bundles.go`: lines 99–110, 492/493 and 529.

The htmx build already fires `oobAfterSwap` with the swapped element as `e.target`; `app.js:724` relies on this. The TC numbering is right: the highest existing ID is TC-1034.

## Findings

### Error toasts sent with a 5xx status never reach the page - Severity: Major
- Affected scope: §2.2 handler steps 4 and 5 (503 "not configured", 502 "forge cannot be reached")
- Finding: `dashboard/templates/page.html:16` configures htmx `responseHandling` to swap only `[234]..` responses. Any other status gets `"swap":false,"error":true`. So the 502 and 503 toast bodies are thrown away. When the forge is down, the operator presses Re-sync, the busy spinner ends, and nothing is said. §6's browser check would not notice, because it only covers the success path.
- Recommendation: Answer these two cases with a 4xx status, or state the htmx behaviour and how the message reaches the operator. Add an assertion to TC-1038 that the 502 case's body is swappable, or that the status is below 500.

### "Moved verbatim" for `recordRow` contradicts the claim that the back-off maps are not touched - Severity: Major
- Affected scope: §2.2 "The poller", the `recordRow` bullet and `ResyncRow` step 4
- Finding: Lines 410–441 of `fixprpoll.go` include `p.mu.Unlock()` at line 410. On a failed `AdvancePullRequest` they also run `delete(p.due, id)` at lines 428–430, and `id` is a local of `pollRow`. Those lines also `return true`, not `(PullRequest, error)`. Moved verbatim:
  - the code would not compile;
  - the code would unlock a mutex that `ResyncRow` does not hold;
  - a re-sync would touch `p.due`, which step 4 says it never does.

  "Verbatim" and "behaviour unchanged" cannot both be true.
- Recommendation: Spell out `recordRow`'s exact boundaries:
  - where the lock is released (in `pollRow`, before the call);
  - that the `p.due` deletion on a store error stays in `pollRow`, driven by `recordRow`'s returned error;
  - how the alert loop's `res.PullRequests` maps to the returned row.

### `prResync` may be non-nil while the forge reader is nil - Severity: Major
- Affected scope: §2.2 "Wiring" (`main.go:596-597`)
- Finding: `newFixPRPollerForges(store, fg)` always returns a poller (`fixprpoll.go:153-160`), and `p.gh` stays nil when `fg == nil`. "Set `srv.prResync = poller` next to `srv.fixPoll = poller`" therefore sets it unconditionally, which contradicts "nil when the forge reader is off". `ResyncRow` would then call `p.gh.pullState` on a nil interface and panic, where the design promises a 503. Assigning a nil `*fixPRPoller` to the interface would also give a typed-nil, which is non-nil.
- Recommendation: Write `if fg != nil { srv.prResync = poller }`, and/or have `ResyncRow` return a sentinel error when `p.gh == nil` that the handler maps to the "not configured" toast.

### The Re-sync form leaves out the `product` filter - Severity: Major
- Affected scope: §2.2 route form fields ("`state`, `kind`, `page`, `open`") and the button's "…filter fields…"
- Finding: The page query includes `product` (§2.1 lists it, and `prview.go:204-205` reads it). The re-sync reply rebuilds `#prsLive` from the form fields alone. On a page filtered to one product, pressing Re-sync would replace the list with every product's rows, while the filter control still shows the single product.
- Recommendation: Add `product` to the form fields and list every hidden input explicitly. Add a TC-1037 assertion that a product-filtered page keeps its filter.

### The `open` value in the Re-sync form is ambiguous and goes stale - Severity: Major
- Affected scope: §2.2 the button ("a new `PRRow.Filter PRFilter` copy set where the page's rows get their `Href` (`prview.go:373`)") and response step 6
- Finding: There are three problems:
  - **Ambiguous value.** At line 373 the filter built for `Href` has `Open` set to the row's own key, while the page filter `f` has the current `open`. Two engineers would pick different values: one makes Re-sync open that row's drawer, the other keeps the page's drawer.
  - **Stale value.** §2.1 makes drawer opens client-side only, and the 30-second poll renders `#prsLive` with `open` deleted. Either way, the `open` hidden inputs in the list soon stop matching the drawer actually shown. A Re-sync after any drawer navigation, or after one poll tick, would replace `#prsDrawerSlot` with the wrong drawer or close it.
  - **Drawer copy has no filter.** The drawer's `PRRow` is copied at `prview.go:328`, before line 373 runs, so the drawer's own form would get an empty filter (and, unless the doc says otherwise, an empty `RowKey`).
- Recommendation: Decide where `open` comes from. Options:
  - Read it on the client from the live `#prsDrawer[data-key]` (for example with `hx-vals` or `hx-include`).
  - Omit `#prsDrawerSlot` from the reply unless the re-synced row is the open one.

  Also say where `RowKey`, `Filter`, `DrawerHref` and `CloseDrawerHref` are set for both the row and the drawer copy.

### A re-sync can move a final row back to open, and the design does not say so - Severity: Major
- Affected scope: §2.2 "What is deliberately the same … and what differs"
- Finding: `AdvancePullRequest` (`pullrequests.go:223-251`) copies the forge's state without checking. A closed pull request that was reopened on the forge would leave the re-sync as open (or draft). The poller would then start reading it again if it is under 90 days old. `FinalAt` stays set, and any bundle that counted it as closed is no longer "complete" (`bundles.go:466-480`). `prFinal` is documented as "a state a row is never read in again" (`pullrequests.go:89`), and the design only covers "a merged row is read once". A re-sync also sets `CheckedAt` to now, which extends a final row's retention under `PrunePullRequests` (`pullrequests.go:271`).
- Recommendation: State the intended outcome when a final row comes back in a different state: allow it, or refuse to record a non-final state for a final row. State the retention effect. Add one test for the closed-then-reopened case.

### The reason for "any signed-in account" contradicts the side effect described later - Severity: Major
- Affected scope: §2.2 "Who may press it" against §2.2 "Differs"
- Finding: The access rationale is that the button "only reads from the forge and records what the forge says, which the poller does anyway". The "Differs" bullet says it reads rows the poller never will. It can then give a merged row a `task:` bundle key, after which the next bundle pass "may plan its test-planner card", an unattended agent run. So any back-office account, not just an admin as for retarget (`handlers_prs.go:58`), can cause an agent card to be planned. The premise behind the access decision is wrong as written. This design touches the back-office surface, so the security lens should also weigh in.
- Recommendation: Restate the rationale with the card-planning effect included, then either keep "any signed-in account" with that stated or gate it with `autoFixAdmin`. Say whether this new path to a planner card needs a decision-log entry; §3 currently says none.

### The address header re-implements `pushURL` in part - Severity: Nit
- Affected scope: §2.1 `handlePRDrawer` step 4
- Finding: The full view sets the address through `pushURL` (`urls.go:360-380`). That function:
  - skips live refreshes (`X-GAOS-Refresh`);
  - compares against `HX-Current-URL`;
  - only replaces when the query differs.

  The design copies just "when `HX-Request`".
- Recommendation: Call `pushURL` with a `BOView{Href: …}`, or say why its other rules do not apply.

### "`page.Drawer` is nil when `open` names no listed row" is not quite right - Severity: Nit
- Affected scope: §2.1 step 3
- Finding: The drawer is built inside the loop over every row in the product scope (`prview.go:296-298`, `326-328`), before the state, kind and page filters run (lines 345–371). A row filtered out of the list still gets a drawer.
- Recommendation: Say "names no row of the products in scope", or filter it.

### The bundle-planning timing ignores the grace period - Severity: Nit
- Affected scope: §2.2 "Differs" (`bundleComplete`, `bundles.go:469`)
- Finding: `bundleComplete` starts at line 466. `setKey` stamps `BundledAt = now` (`bundles.go:85`), so planning waits `bundleGrace` (10 minutes, `bundles.go:30`), not just "the next bundle pass".
- Recommendation: Fix the line reference and mention the 10-minute grace.

### The test named for TC-851 does not exist - Severity: Nit
- Affected scope: §2.3 last paragraph ("`TestPollRow…` / TC-851")
- Finding: No `TestPollRow*` exists. The register maps TC-851 to `TestThePollerReadsTheTemplateOfARowItNeverPolled` (`fixprpoll_test.go`).
- Recommendation: Use the real name.

### The list of count locations points to a file a reviewer cannot read and leaves out the register files - Severity: Nit
- Affected scope: §3 first bullet
- Finding: "Every place in `.claude/rules/qa-test-plan.md` §3" cannot be checked from the document. `deploy/check-workspace.sh:118,133-134` also checks `pustaka/docs/assets/toc/product.js` and `pustaka/docs/product/qa-test-plan.html`, where the four new rows also go. Neither is named.
- Recommendation: List the files directly.

### What happens to focus after a Re-sync is not stated - Severity: Nit
- Affected scope: §2.1 "Focus is unchanged" and §2.2 response step 6
- Finding: The re-sync reply re-renders the drawer with `data-fresh`, so `app.js:744` moves focus into the drawer even when the button was pressed on a list row. When no drawer is open, the replaced `#prsLive` drops focus from the button entirely.
- Recommendation: State the intended focus after a Re-sync. One option is to render the slot without `data-fresh` in the re-sync reply.

### A non-template product gets a misleading toast - Severity: Nit
- Affected scope: §2.2 `ResyncRow` step 5 and the success toast
- Finding: `recordRow` only parses the template when `templateProducts()[r.ProductID]` (`fixprpoll.go:417`, which reads `GAOS_PR_TEMPLATE_PRODUCTS`). If a product is removed from that variable after its rows were alerted, Re-sync reads the forge, records nothing, and says "still names no task code".
- Recommendation: Hide the button, or refuse with a clear toast, when the product is not template-enabled.

The sections not listed above are sound: the problem statement, the CSS/grid reasoning, the alert no-resend reasoning, the alternatives, the non-goals and the TC numbering.

Counts: B=0 M=7 N=7
