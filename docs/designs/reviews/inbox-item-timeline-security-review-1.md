# inbox-item-timeline — security review, round 1

Reviewer: `gaos-goldfish-security`. Input: the design document and the rubric paths only.

# Security review: A timeline on the read-only page of an inbox item (revision 1)

## Paraphrase

### What this proposes

- The public, token-authenticated page `/ro/{token}` gets a two- or three-row stepper for inbox items: question arrived, answered or expired, and delivered to the QA tool.
- The rows come from the existing `ExternalItem` projection. The existing poll route `/ro/{token}/timeline` starts answering for `inbox` tokens as well as policy cards.
- The poll JSON gains `failed`, `heading` and `since`. Both kinds of stepper gain a state chip, a tab-title mark and a live-region message.
- Hidden tabs, which stop polling today, poll every 30 seconds.
- There is no new route, store method, event or schema statement. `AnsweredBy`, the answer and `Delivery.LastError` are kept out of the steps.

### How the existing system works, per this document

- A signed, expiring link shows one defect, inbox item or card without a login. Only policy cards have a stepper, and it polls every 4 seconds while visible.
- An outside client asks a question and the operator answers it. For `qa-tools` items a worker pushes the answer, with up to five attempts. Other clients poll for it.
- An invalid token is rejected before any store call.

Both sections could be paraphrased, so there is no comprehension finding.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | Failure |
|---|---|---|---|---|
| Public browser → `/ro/{token}/timeline` | HMAC-SHA256 token, constant-time compare, expiry (`dashboard/readonly_link.go:80-110`) | The signed product, kind and target | Kind allowlist (`:112-114`) | 404, 410 or 503 |
| Public edge → VM | The tunnel | None for `/app` | No rate limit outside `/docs` and two API routes (`deploy/edge/gaos.conf:45-48`, `:77`) | Client backs off to 30 s |
| Dashboard → in-memory projection | Process-internal | Product and external id from the signed payload | n/a | 404 |

**Abuse cases checked, no finding:**

- **Forged token or IDOR:** product and target come only from the signed payload. A `defect` token still gets 404.
- **Cross-client minting:** minting needs QA scope (`dashboard/readonly_link.go:125`). A client with the inbox capability is dropped if it lists a QA product (`dashboard/api_v1.go:235-240`).
- **Injection:** the server uses `html/template`, and the script writes step values with `textContent` and `createTextNode` (`dashboard/readonly_timeline.go:265-274`). Its `innerHTML` is a constant.
- **CSRF or writes:** the route is GET only, and the poll omits credentials.
- **Operator identity:** the design relies on no "operator only" rule.
- **Egress and event catalog (BR-32, BR-05):** neither is touched.

## Findings

### SEC-1 Unthrottled public polling now runs a full event-stream scan, for up to 30 days per tab - Severity: Medium
- Component: public poll route, store read lock
- Evidence: `docs/designs/inbox-item-timeline.md:49`, `:159-161`; `dashboard/external_inbox.go:132-190` and `:262-265`; `dashboard/readonly_link.go:28`; `deploy/edge/gaos.conf:45-48`; `dashboard/inbox_worker.go:117-121`
- Attack path: Anyone holding one valid link can request the poll in a loop, or leave many tabs open.
  - Each poll scans every event of every product and rebuilds every inbox item, while holding the store's read lock. Writers wait behind those reads, so the back office slows too.
  - The edge does not rate-limit `/app`, and the design adds no limit.
  - Section 5 item 4 accepts items that never finish when the QA outbound is not configured. Their tabs poll until the token expires, which can be 30 days.
  - The page load already costs the same scan. What is new is that it repeats automatically and continues in hidden tabs. The design states the cost but gives no bound.
- Remediation:
  - Add a per-client edge limit for `/app/ro/`, using the existing `$gaos_client_key` pattern, and list the edge files in section 4.5. Alternatively, add a small in-process cache of the built timeline, keyed by product and item, with a lifetime of 2 to 4 seconds.
  - Lengthen the interval when nothing changes (for example to 30 s after 10 minutes), and stop hidden-tab polling after a fixed time.
  - State the chosen bound in section 5 and test it.
- Effort: small

### SEC-2 The bearer token sits in the polled URL, and the proxy access log is on - Severity: Medium
- Component: token handling, access logs
- Evidence: `dashboard/readonly_timeline.go:254` (the poll URL is built from the page path); `deploy/stacks/compose.prod.yaml:68`, `deploy/stacks/traefik.yml:66`; `docs/designs/inbox-item-timeline.md:158-160`
- Attack path: Anyone who can read the proxy logs, or a copy or backup of them, can recover a working link and open the item's question, answer and note until it expires.
  - The exposure already exists for page loads. The design extends token-bearing polls to inbox items and to hidden tabs, up to about 2,880 lines a day for one hidden tab and 21,600 for a visible one.
  - The document calls the link a bearer credential but never mentions logs.
  - GAOS's own traffic recorder is not affected: it never stores the token (`dashboard/traffic.go:633-669`).
  - I did not verify log retention, or whether the edge nginx keeps its default access log.
- Remediation: Drop or redact the request path for `/app/ro/` in the Traefik and edge access logs. If that is outside this change, record it in section 5 as an accepted risk, with the log retention and who can read the logs, and open a follow-up.
- Effort: small

### SEC-3 A link that cannot be revoked becomes a live monitor, while the page still says "snapshot" - Severity: Low
- Component: read-only link lifetime
- Evidence: `dashboard/readonly_link.go:80-110` (validity is signature and expiry only), `:297` (footer text); `docs/designs/inbox-item-timeline.md:49`, `:162`
- Attack path: Someone who receives a forwarded or leaked link can watch, in near real time, when the operator answers and whether delivery worked. The operator cannot withdraw one link; short of rotating the shared signing key, it works until expiry. Reloading the page already allowed this by hand.
- Remediation: State in section 5 that a link cannot be revoked, and change the footer so it does not call a self-updating page a snapshot. Track per-link revocation as a separate item.
- Effort: quick-win

### SEC-4 The disclosure claim is inaccurate, and stored text is used where a constant would do - Severity: Low
- Component: timeline content
- Evidence: `docs/designs/inbox-item-timeline.md:46`, `:50`, `:62`, `:158`; `dashboard/api_inbox.go:134-139`; `dashboard/readonly_link.go:384-411`; `pustaka/docs/product/brd.html:1328`
- Attack path: A link holder learns facts the page does not show today: when the item was asked and answered, its deadline, delivery state, attempt count, and that the QA integration is failing.
  - Section 5 item 1 says the timeline "discloses less than the page it sits on". It is less sensitive, but it is additional.
  - The BR at `brd.html:1328` says the read-only journey uses a closed set of phrases and carries no name. The design interpolates the stored source label. For pushed items that label is always the constant "QA tool", so the exception in decision 2 is not needed.
- Remediation: Use the `ExternalSource` constant in rows 3a to 3d and remove the free-text exception. Reword section 5 item 1 to list the new facts and accept them. Extend the business rule's wording to cover inbox items.
- Effort: quick-win

### SEC-5 The leak tests do not cover every excluded field on every output - Severity: Low
- Component: tests
- Evidence: `docs/designs/inbox-item-timeline.md:90`, `:168-170`
- Attack path: A later change could add the answer, the chosen option or the operator's note to the poll JSON without a test failing.
  - TC-1530 checks the route's answer only for the answerer and the delivery error.
  - TC-1528 checks the answer text, but only on the builder, and it does not name the chosen option.
  - TC-1529 lists no check that the HTML page omits the answerer and the delivery error.
- Remediation: Seed distinct marker values for the answerer, option label, answer text, question, context and last error. Assert that none appears in the poll body, and that the answerer and last error do not appear in the page.
- Effort: quick-win

## Note for the author (not a security finding)

- **Attempt count:** the script's change signature leaves out `detail` (`dashboard/readonly_timeline.go:255`). A move from `percobaan 2` to `percobaan 3` would not redraw.
- **Hidden tab:** the `visibilitychange` listener calls `stop()` when the tab hides (`:316`). The design does not say to remove that branch, and if it stays, hidden-tab polling never runs.

Counts: Critical=0 High=0 Medium=2 Low=3
